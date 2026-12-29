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

	"evuedit/internal/evutiktok"
)

const tiktokTestToken = "tt-cli-test-token-123456"

// useMockTikTok points the TikTok client at a local mock for one test.
func useMockTikTok(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	original := newTikTokClient
	newTikTokClient = func() (*evutiktok.Client, error) {
		return evutiktok.NewClientWithHTTPClient(server.Client(), server.URL, tiktokTestToken, nil), nil
	}
	t.Cleanup(func() { newTikTokClient = original })
}

func tiktokHandler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s", r.Method)
		}
		if strings.Contains(r.URL.Path, "report/integrated") {
			_, _ = w.Write([]byte(`{"code":0,"message":"OK","data":{"list":[{"dimensions":{"campaign_id":"1800000000000000001"},"metrics":{"spend":"25.00"}}],"page_info":{"total_number":3}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"message":"OK","data":{"list":[{"campaign_id":"1","campaign_name":"Spring"},{"campaign_id":"2","campaign_name":"Summer"}]}}`))
	}
}

func TestTikTokCLIPrintsAnswerAndDataWithoutToken(t *testing.T) {
	useMockTikTok(t, tiktokHandler(t))
	var out, errOut bytes.Buffer
	err := (tiktokTool{}).Run([]string{"--action", "list_objects", "--advertiser-id", "7000000000001", "--object-type", "campaigns"}, &out, &errOut)
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut.String())
	}
	if strings.Contains(out.String(), tiktokTestToken) {
		t.Fatal("token leaked")
	}
	var result struct {
		Answer string `json:"answer"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || !strings.Contains(result.Answer, "1. Spring: ID 1") {
		t.Fatalf("%v answer=%q\n%s", err, result.Answer, out.String())
	}
	out.Reset()
	err = (tiktokTool{}).Run([]string{"--action", "get_insights", "--advertiser-id", "7000000000001"}, &out, &errOut)
	if err != nil || !strings.Contains(out.String(), "1800000000000000001") || !strings.Contains(out.String(), "3 in total") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestTikTokCLIOutputFileAndValidation(t *testing.T) {
	useMockTikTok(t, tiktokHandler(t))
	dir := t.TempDir()
	args := []string{"--action", "get_insights", "--advertiser-id", "7000000000001", "--output", "r.json", "--output-dir", dir}
	if err := (tiktokTool{}).Run(args, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "r.json"))
	if err != nil || strings.Contains(string(data), tiktokTestToken) {
		t.Fatalf("%v %s", err, data)
	}
	if err := (tiktokTool{}).Run(args, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("overwrite not refused: %v", err)
	}
	for _, bad := range []string{"../x.json", "x.txt", "a/b.json"} {
		if err := (tiktokTool{}).Run([]string{"--action", "get_insights", "--advertiser-id", "7000000000001", "--output", bad, "--output-dir", dir}, io.Discard, io.Discard); err == nil {
			t.Errorf("output %q accepted", bad)
		}
	}
	if err := (tiktokTool{}).Run([]string{"--action", "delete_campaign"}, io.Discard, io.Discard); err == nil {
		t.Fatal("unknown action accepted")
	}
}

func TestTikTokCLITokenOnlyFromEnvironmentAndOptionsNeedNoToken(t *testing.T) {
	t.Setenv("TIKTOK_ACCESS_TOKEN", "")
	err := (tiktokTool{}).Run([]string{"--action", "list_advertisers"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "TIKTOK_ACCESS_TOKEN") {
		t.Fatalf("error = %v", err)
	}
	if err := (tiktokTool{}).Run([]string{"--action", "list_advertisers", "--access-token", "x"}, io.Discard, io.Discard); err == nil {
		t.Fatal("an --access-token flag was accepted")
	}
	var out bytes.Buffer
	if err := (tiktokTool{}).Run([]string{"--action", "list_report_options"}, &out, io.Discard); err != nil || !strings.Contains(out.String(), "metric(s)") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestPlannerKnowsTikTokModule(t *testing.T) {
	if got := plannerAgentForModule("evutiktok"); got != "tiktok" {
		t.Fatalf("agent for evutiktok = %q", got)
	}
	tools, err := loadPlannerTools("evutiktok")
	if err != nil || len(tools) != 1 || tools[0].Name != "run_tiktok_ads" {
		t.Fatalf("loadPlannerTools(evutiktok) = %v, %v", tools, err)
	}
	for _, property := range []string{"action", "advertiser_id", "data_level", "metrics", "date_preset", "compare_since", "output", "output_dir"} {
		if !plannerToolHasProperty(tools[0], property) || !toolRequiresProperty(tools[0], property) {
			t.Fatalf("schema property %q missing or not required", property)
		}
	}
	var out strings.Builder
	call := plannerOutput{Name: "run_tiktok_ads", Arguments: `{"action":"get_insights","advertiser_id":"7000000000001","object_type":null,"status":null,"data_level":"AUCTION_CAMPAIGN","time_granularity":null,"breakdowns":null,"date_preset":"last_7d","since":null,"until":null,"compare_since":null,"compare_until":null,"campaign_ids":null,"adgroup_ids":null,"ad_ids":null,"metrics":"spend,clicks","fields":null,"page":null,"page_size":null,"output":null,"output_dir":null}`}
	if err := printSuggestion(&out, call); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Suggested agent: tiktok", "Suggested module: evutiktok", "--module evutiktok", "--advertiser-id '7000000000001'", "--data-level 'AUCTION_CAMPAIGN'", "--metrics 'spend,clicks'"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("suggestion missing %q:\n%s", want, out.String())
		}
	}
}

func TestTikTokCapabilityAdvertisedOnlyWithToken(t *testing.T) {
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
	t.Setenv("TIKTOK_ACCESS_TOKEN", "")
	if strings.Contains(list(), `"evutiktok"`) {
		t.Fatal("evutiktok advertised without TIKTOK_ACCESS_TOKEN")
	}
	t.Setenv("TIKTOK_ACCESS_TOKEN", tiktokTestToken)
	body := list()
	if !strings.Contains(body, `"evutiktok"`) || strings.Contains(body, tiktokTestToken) {
		t.Fatal("evutiktok not advertised, or token leaked")
	}
}

func TestTikTokServerJobReturnsInlineJSON(t *testing.T) {
	useMockTikTok(t, tiktokHandler(t))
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
		_ = writer.WriteField("module", "evutiktok")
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
	options := `{"action":"list_objects","advertiser_id":"7000000000001","object_type":"campaigns","status":null,"data_level":null,"time_granularity":null,"breakdowns":null,"date_preset":null,"since":null,"until":null,"compare_since":null,"compare_until":null,"campaign_ids":null,"adgroup_ids":null,"ad_ids":null,"metrics":null,"fields":null,"page":null,"page_size":null,"output":null,"output_dir":null}`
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
		if len(view.ResultFiles) != 1 || !strings.HasSuffix(view.ResultFiles[0], "output.json") {
			t.Fatalf("result files = %#v", view.ResultFiles)
		}
		out, err := buildJobResponse(job, service.outputDir)
		if err != nil || !strings.Contains(out.Answer, "1. Spring: ID 1") {
			t.Fatalf("%v answer=%q", err, out.Answer)
		}
		if raw, _ := json.Marshal(out.RawData); strings.Contains(string(raw), tiktokTestToken) {
			t.Fatal("job response leaked the token")
		}
		bad := submit(strings.Replace(options, `"output_dir":null`, `"output_dir":null,"method":"POST"`, 1))
		defer bad.Body.Close()
		if bad.StatusCode != http.StatusBadRequest {
			t.Fatalf("unknown option status = %d, want 400", bad.StatusCode)
		}
		return
	}
	t.Fatal("job did not finish")
}
