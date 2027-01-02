package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"evuedit/internal/evumeta"
)

const metaTestToken = "EAAB-test-token-123"

// useMockMeta points the Meta client at a local Graph mock for one test.
func useMockMeta(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	original := newMetaClient
	newMetaClient = func() (*evumeta.Client, error) {
		return evumeta.NewClientWithHTTPClient(server.Client(), server.URL+"/v26.0", metaTestToken, ""), nil
	}
	t.Cleanup(func() { newMetaClient = original })
	return server
}

func campaignsHandler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s", r.Method)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"1","name":"Spring"},{"id":"2","name":"Summer"}],"paging":{"cursors":{"after":"CUR"},"next":"https://graph.facebook.com/x?access_token=` + metaTestToken + `"}}`))
	}
}

func TestMetaCLIPrintsAnswerAndDataWithoutToken(t *testing.T) {
	useMockMeta(t, campaignsHandler(t))
	var out, errOut bytes.Buffer
	err := (metaTool{}).Run([]string{"--action", "list_objects", "--parent-id", "act_123456789", "--object-type", "campaigns", "--limit", "2"}, &out, &errOut)
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut.String())
	}
	if strings.Contains(out.String(), metaTestToken) || strings.Contains(out.String(), "access_token") {
		t.Fatalf("token leaked: %s", out.String())
	}
	var result struct {
		Action string `json:"action"`
		Answer string `json:"answer"`
		Data   struct {
			Data   []map[string]any `json:"data"`
			Paging struct {
				HasNextPage bool `json:"hasNextPage"`
			} `json:"paging"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Action != "list_objects" || len(result.Data.Data) != 2 || !result.Data.Paging.HasNextPage ||
		!strings.Contains(result.Answer, "1. Spring: ID 1") || !strings.Contains(result.Answer, "has more results") {
		t.Fatalf("unexpected result: %s", out.String())
	}
}

func TestMetaCLIOutputFileAndValidation(t *testing.T) {
	useMockMeta(t, campaignsHandler(t))
	dir := t.TempDir()
	base := []string{"--action", "list_ad_accounts", "--output-dir", dir}
	var out, errOut bytes.Buffer
	if err := (metaTool{}).Run(append(append([]string{}, base...), "--output", "accounts.json"), &out, &errOut); err != nil {
		t.Fatalf("%v\n%s", err, errOut.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "accounts.json")); err != nil {
		t.Fatalf("result file missing: %v", err)
	}
	if err := (metaTool{}).Run(append(append([]string{}, base...), "--output", "accounts.json"), &out, &errOut); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("overwrite was not refused: %v", err)
	}
	for _, args := range [][]string{
		{},
		{"--action", "create_campaign"},
		{"--action", "list_ad_accounts", "--output", "../x.json"},
		{"--action", "list_ad_accounts", "--output", "x.txt"},
		{"--action", "list_ad_accounts", "--limit", "-1"},
		{"--action", "get_ad_account", "--account-id", "nope"},
	} {
		if err := (metaTool{}).Run(args, io.Discard, io.Discard); err == nil {
			t.Errorf("args %v accepted", args)
		}
	}
}

func TestMetaCLIRequiresTokenFromEnvironment(t *testing.T) {
	t.Setenv("META_ACCESS_TOKEN", "")
	err := (metaTool{}).Run([]string{"--action", "list_ad_accounts"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "META_ACCESS_TOKEN") {
		t.Fatalf("error = %v", err)
	}
	// There is deliberately no flag for the token (it would show up in the process list).
	if err := (metaTool{}).Run([]string{"--action", "list_ad_accounts", "--access-token", "x"}, io.Discard, io.Discard); err == nil {
		t.Fatal("an --access-token flag was accepted")
	}
}

func TestPlannerKnowsMetaModule(t *testing.T) {
	if got := plannerAgentForModule("evumeta"); got != "meta" {
		t.Fatalf("agent for evumeta = %q", got)
	}
	tools, err := loadPlannerTools("evumeta")
	if err != nil || len(tools) != 1 || tools[0].Name != "run_meta_ads" {
		t.Fatalf("loadPlannerTools(evumeta) = %v, %v", tools, err)
	}
	for _, property := range []string{"action", "object_id", "date_preset", "output", "output_dir"} {
		if !plannerToolHasProperty(tools[0], property) || !toolRequiresProperty(tools[0], property) {
			t.Fatalf("schema property %q missing or not required (strict mode needs all)", property)
		}
	}
	var out strings.Builder
	call := plannerOutput{Name: "run_meta_ads", Arguments: `{"action":"get_insights","account_id":null,"object_id":"act_123456789","parent_id":null,"object_type":null,"fields":null,"level":"campaign","date_preset":"last_7d","since":null,"until":null,"time_increment":null,"breakdowns":null,"effective_status":null,"limit":null,"after":null,"output":null,"output_dir":null}`}
	if err := printSuggestion(&out, call); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Suggested agent: meta", "Suggested module: evumeta", "--module evumeta", "--action 'get_insights'", "--object-id 'act_123456789'", "--date-preset 'last_7d'"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("suggestion missing %q:\n%s", want, out.String())
		}
	}
}

func TestMetaCapabilityAdvertisedWithoutServerToken(t *testing.T) {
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
	t.Setenv("META_ACCESS_TOKEN", "")
	// Jobs can carry a user's own account, so no server token is needed.
	if !strings.Contains(list(), `"evumeta"`) {
		t.Fatal("evumeta not advertised without META_ACCESS_TOKEN")
	}
	t.Setenv("META_ACCESS_TOKEN", metaTestToken)
	body := list()
	if !strings.Contains(body, `"evumeta"`) {
		t.Fatal("evumeta not advertised with META_ACCESS_TOKEN")
	}
	if strings.Contains(body, metaTestToken) {
		t.Fatal("capabilities leaked the token")
	}
}

func TestMetaServerJobReturnsInlineJSON(t *testing.T) {
	useMockMeta(t, campaignsHandler(t))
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
		_ = writer.WriteField("module", "evumeta")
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
	all := func(action string) string {
		return `{"action":"` + action + `","account_id":null,"object_id":null,"parent_id":"act_123456789","object_type":"campaigns","fields":null,"level":null,"date_preset":null,"since":null,"until":null,"time_increment":null,"breakdowns":null,"effective_status":null,"limit":2,"after":null,"output":null,"output_dir":null}`
	}
	response := submit(all("list_objects"))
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
		if !strings.Contains(out.Answer, "1. Spring: ID 1") {
			t.Fatalf("answer = %q", out.Answer)
		}
		if raw, _ := json.Marshal(out.RawData); strings.Contains(string(raw), metaTestToken) {
			t.Fatal("job response leaked the token")
		}
		// Non-read actions and unknown options cannot be smuggled in.
		bad := submit(strings.Replace(all("list_objects"), `"after":null`, `"after":null,"method":"POST"`, 1))
		defer bad.Body.Close()
		if bad.StatusCode != http.StatusBadRequest {
			t.Fatalf("unknown option status = %d, want 400", bad.StatusCode)
		}
		return
	}
	t.Fatal("job did not finish")
}

func newMultipart(body *bytes.Buffer) *multipart.Writer { return multipart.NewWriter(body) }
