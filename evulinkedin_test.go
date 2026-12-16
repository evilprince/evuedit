package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"evuedit/internal/evulinkedin"
)

const linkedinTestToken = "AQV-cli-test-token-123"

// useMockLinkedIn points the LinkedIn client at a local mock for one test.
func useMockLinkedIn(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	original := newLinkedInClient
	newLinkedInClient = func() (*evulinkedin.Client, error) {
		return evulinkedin.NewClientWithHTTPClient(server.Client(), server.URL, linkedinTestToken, evulinkedin.DefaultAPIVersion), nil
	}
	t.Cleanup(func() { newLinkedInClient = original })
}

func linkedinCampaignsHandler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s", r.Method)
		}
		if strings.Contains(r.URL.Path, "adAnalytics") {
			_, _ = w.Write([]byte(`{"elements":[{"pivotValues":["urn:li:sponsoredCampaign:1"],"impressions":1000,"clicks":50,"costInLocalCurrency":"25.00"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"elements":[{"id":1,"name":"Spring"},{"id":2,"name":"Summer"}],"metadata":{"nextPageToken":"NEXT"}}`))
	}
}

func TestLinkedInCLIPrintsAnswerAndDataWithoutToken(t *testing.T) {
	useMockLinkedIn(t, linkedinCampaignsHandler(t))
	var out, errOut bytes.Buffer
	err := (linkedinTool{}).Run([]string{"--action", "list_objects", "--account-id", "123456789", "--object-type", "campaigns", "--page-size", "2"}, &out, &errOut)
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut.String())
	}
	if strings.Contains(out.String(), linkedinTestToken) {
		t.Fatalf("token leaked: %s", out.String())
	}
	var result struct {
		Action string `json:"action"`
		Answer string `json:"answer"`
		Data   struct {
			Elements []map[string]any `json:"elements"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Action != "list_objects" || len(result.Data.Elements) != 2 ||
		!strings.Contains(result.Answer, "Returned 2 object(s).") || !strings.Contains(result.Answer, "--page-token") {
		t.Fatalf("unexpected result: %s", out.String())
	}
}

func TestLinkedInCLIAnalyticsAddsDerivedMetrics(t *testing.T) {
	useMockLinkedIn(t, linkedinCampaignsHandler(t))
	var out bytes.Buffer
	if err := (linkedinTool{}).Run([]string{"--action", "get_analytics", "--account-id", "123456789", "--date-preset", "last_7d"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"ctrPercent": 5`) || !strings.Contains(out.String(), `"cpc": 0.5`) || !strings.Contains(out.String(), "Returned 1 analytics row(s).") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestLinkedInCLIOutputFileAndValidation(t *testing.T) {
	useMockLinkedIn(t, linkedinCampaignsHandler(t))
	dir := t.TempDir()
	base := []string{"--action", "list_ad_accounts", "--output-dir", dir}
	var out bytes.Buffer
	if err := (linkedinTool{}).Run(append(append([]string{}, base...), "--output", "accounts.json"), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "accounts.json")); err != nil {
		t.Fatalf("result file missing: %v", err)
	}
	if err := (linkedinTool{}).Run(append(append([]string{}, base...), "--output", "accounts.json"), &out, io.Discard); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("overwrite was not refused: %v", err)
	}
	for _, args := range [][]string{
		{},
		{"--action", "create_campaign"},
		{"--action", "list_ad_accounts", "--output", "../x.json"},
		{"--action", "list_ad_accounts", "--output", "x.txt"},
		{"--action", "list_ad_accounts", "--page-size", "-1"},
		{"--action", "get_ad_account", "--account-id", "nope"},
		{"--action", "compare_periods", "--account-id", "123456789", "--since", "2026-12-01", "--until", "2026-12-07"},
	} {
		if err := (linkedinTool{}).Run(args, io.Discard, io.Discard); err == nil {
			t.Errorf("args %v accepted", args)
		}
	}
}

func TestLinkedInCLIRequiresTokenFromEnvironment(t *testing.T) {
	t.Setenv("LINKEDIN_ACCESS_TOKEN", "")
	err := (linkedinTool{}).Run([]string{"--action", "list_ad_accounts"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "LINKEDIN_ACCESS_TOKEN") {
		t.Fatalf("error = %v", err)
	}
	// There is deliberately no flag for the token (it would show up in the process list).
	if err := (linkedinTool{}).Run([]string{"--action", "list_ad_accounts", "--access-token", "x"}, io.Discard, io.Discard); err == nil {
		t.Fatal("an --access-token flag was accepted")
	}
}

func TestPlannerKnowsLinkedInModule(t *testing.T) {
	if got := plannerAgentForModule("evulinkedin"); got != "linkedin" {
		t.Fatalf("agent for evulinkedin = %q", got)
	}
	tools, err := loadPlannerTools("evulinkedin")
	if err != nil || len(tools) != 1 || tools[0].Name != "run_linkedin_ads" {
		t.Fatalf("loadPlannerTools(evulinkedin) = %v, %v", tools, err)
	}
	for _, property := range []string{"action", "account_id", "pivot", "date_preset", "compare_since", "output", "output_dir"} {
		if !plannerToolHasProperty(tools[0], property) || !toolRequiresProperty(tools[0], property) {
			t.Fatalf("schema property %q missing or not required (strict mode needs all)", property)
		}
	}
	var out strings.Builder
	call := plannerOutput{Name: "run_linkedin_ads", Arguments: `{"action":"get_analytics","account_id":"123456789","object_type":null,"object_id":null,"account_type":null,"status":null,"campaign_group_id":null,"campaign_id":null,"pivot":"CAMPAIGN","time_granularity":null,"date_preset":"last_30d","since":null,"until":null,"compare_since":null,"compare_until":null,"campaign_ids":null,"campaign_group_ids":null,"metrics":null,"page_size":null,"page_token":null,"output":null,"output_dir":null}`}
	if err := printSuggestion(&out, call); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Suggested agent: linkedin", "Suggested module: evulinkedin", "--module evulinkedin", "--action 'get_analytics'", "--account-id '123456789'", "--pivot 'CAMPAIGN'", "--date-preset 'last_30d'"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("suggestion missing %q:\n%s", want, out.String())
		}
	}
	// Meta and LinkedIn tool names must not shadow each other.
	meta := plannerOutput{Name: "run_meta_ads", Arguments: `{"action":"list_ad_accounts"}`}
	out.Reset()
	if err := printSuggestion(&out, meta); err != nil || !strings.Contains(out.String(), "Suggested module: evumeta") {
		t.Fatalf("meta suggestion: %v\n%s", err, out.String())
	}
}

func TestLinkedInCapabilityAdvertisedOnlyWithToken(t *testing.T) {
	list := func() string {
		service := newJobService(serverOptions{token: "test-token", dataDir: t.TempDir(), maxBytes: 1 << 20})
		server := newInferenceTestServer(t, service)
		request, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/capabilities", nil)
		request.Header.Set("Authorization", "Bearer test-token")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		return string(data)
	}
	t.Setenv("LINKEDIN_ACCESS_TOKEN", "")
	if strings.Contains(list(), `"evulinkedin"`) {
		t.Fatal("evulinkedin advertised without LINKEDIN_ACCESS_TOKEN")
	}
	t.Setenv("LINKEDIN_ACCESS_TOKEN", linkedinTestToken)
	body := list()
	if !strings.Contains(body, `"evulinkedin"`) {
		t.Fatal("evulinkedin not advertised with LINKEDIN_ACCESS_TOKEN")
	}
	if strings.Contains(body, linkedinTestToken) {
		t.Fatal("capabilities leaked the token")
	}
}

func TestLinkedInServerJobReturnsInlineJSON(t *testing.T) {
	useMockLinkedIn(t, linkedinCampaignsHandler(t))
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0700); err != nil {
		t.Fatal(err)
	}
	service := newJobService(serverOptions{token: "test-token", dataDir: dataDir, maxBytes: 1 << 20})
	service.start()
	t.Cleanup(service.cancelAll)
	server := newInferenceTestServer(t, service)

	submit := func(options string) *http.Response {
		body := &bytes.Buffer{}
		writer := newMultipart(body)
		_ = writer.WriteField("module", "evulinkedin")
		_ = writer.WriteField("options", options)
		_ = writer.Close()
		request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/jobs", body)
		request.Header.Set("Authorization", "Bearer test-token")
		request.Header.Set("Content-Type", writer.FormDataContentType())
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	options := `{"action":"list_objects","object_type":"campaigns","account_id":"123456789","object_id":null,"account_type":null,"status":null,"campaign_group_id":null,"campaign_id":null,"pivot":null,"time_granularity":null,"date_preset":null,"since":null,"until":null,"compare_since":null,"compare_until":null,"campaign_ids":null,"campaign_group_ids":null,"metrics":null,"page_size":2,"page_token":null,"output":null,"output_dir":null}`
	response := submit(options)
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		data, _ := io.ReadAll(response.Body)
		t.Fatalf("status=%d %s", response.StatusCode, data)
	}
	var snapshot jobView
	if err := json.NewDecoder(response.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job := service.getJob(snapshot.ID)
		view := job.snapshot()
		if view.State == "failed" {
			t.Fatalf("job failed: %s", view.Error)
		}
		if view.State != "succeeded" {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if len(view.ResultFiles) != 1 || !strings.HasSuffix(view.ResultFiles[0], "output.json") || !strings.HasPrefix(view.ResultFiles[0], snapshot.ID+"-") {
			t.Fatalf("result files = %#v", view.ResultFiles)
		}
		out, err := buildJobResponse(job, service.outputDir)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Answer, "Returned 2 object(s).") {
			t.Fatalf("answer = %q", out.Answer)
		}
		if raw, _ := json.Marshal(out.RawData); strings.Contains(string(raw), linkedinTestToken) {
			t.Fatal("job response leaked the token")
		}
		// Unknown options cannot be smuggled in.
		bad := submit(strings.Replace(options, `"output_dir":null`, `"output_dir":null,"method":"POST"`, 1))
		defer bad.Body.Close()
		if bad.StatusCode != http.StatusBadRequest {
			t.Fatalf("unknown option status = %d, want 400", bad.StatusCode)
		}
		return
	}
	t.Fatal("job did not finish")
}
