package main

import (
	"archive/zip"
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

	"evuedit/internal/evumsads"
)

const (
	msadsTestToken = "msads-cli-token-123456"
	msadsTestDev   = "msads-cli-developer-123"
)

func msadsZip(content string) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.Create("report.csv")
	_, _ = f.Write([]byte(content))
	_ = w.Close()
	return buf.Bytes()
}

// useMockMsads points the Microsoft Advertising client at a local mock for one test.
func useMockMsads(t *testing.T) {
	t.Helper()
	mux := http.NewServeMux()
	var server *httptest.Server
	mux.HandleFunc("/download", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(msadsZip("\"CampaignId\",\"CampaignName\",\"Clicks\"\n\"111\",\"Spring\",\"35\"\n\"222\",\"Summer\",\"5\"\n"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/GenerateReport/Submit"):
			_, _ = w.Write([]byte(`{"ReportRequestId":"rid-1"}`))
		case strings.HasSuffix(r.URL.Path, "/GenerateReport/Poll"):
			_, _ = w.Write([]byte(`{"ReportRequestStatus":{"Status":"Success","ReportDownloadUrl":"` + server.URL + `/download?x=1"}}`))
		default:
			_, _ = w.Write([]byte(`{"Campaigns":[{"Id":"1","Name":"Spring"},{"Id":"2","Name":"Summer"}]}`))
		}
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)
	original := newMsadsClient
	newMsadsClient = func() (*evumsads.Client, error) {
		return evumsads.NewClientWithHTTPClient(server.Client(), server.URL, msadsTestDev, msadsTestToken, "5555", nil), nil
	}
	t.Cleanup(func() { newMsadsClient = original })
}

func TestMsadsCLIPrintsAnswerAndDataWithoutTokens(t *testing.T) {
	useMockMsads(t)
	var out, errOut bytes.Buffer
	err := (msadsTool{}).Run([]string{"--action", "list_objects", "--account-id", "123456789", "--object-type", "campaigns"}, &out, &errOut)
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut.String())
	}
	var result struct {
		Answer string `json:"answer"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || !strings.Contains(result.Answer, "1. Spring: ID 1") {
		t.Fatalf("%v answer=%q\n%s", err, result.Answer, out.String())
	}
	out.Reset()
	err = (msadsTool{}).Run([]string{"--action", "get_report", "--account-id", "123456789", "--report-type", "campaign", "--columns", "CampaignId,CampaignName,Clicks"}, &out, &errOut)
	if err != nil || !strings.Contains(out.String(), "Microsoft Ads in the last 30 days:") || !strings.Contains(out.String(), "Spring") {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, secret := range []string{msadsTestToken, msadsTestDev} {
		if strings.Contains(out.String(), secret) {
			t.Fatal("credential leaked")
		}
	}
}

func TestMsadsCLIOutputFileAndValidation(t *testing.T) {
	useMockMsads(t)
	dir := t.TempDir()
	args := []string{"--action", "get_report", "--account-id", "123456789", "--report-type", "campaign", "--columns", "CampaignId,CampaignName,Clicks", "--output", "r.json", "--output-dir", dir}
	if err := (msadsTool{}).Run(args, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "r.json")); err != nil || !strings.Contains(string(data), "Spring") {
		t.Fatalf("%v %s", err, data)
	}
	if err := (msadsTool{}).Run(args, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("overwrite not refused: %v", err)
	}
	for _, bad := range []string{"../x.json", "x.txt"} {
		if err := (msadsTool{}).Run([]string{"--action", "list_report_options", "--output", bad, "--output-dir", dir}, io.Discard, io.Discard); err == nil {
			t.Errorf("output %q accepted", bad)
		}
	}
	if err := (msadsTool{}).Run([]string{"--action", "delete_campaign"}, io.Discard, io.Discard); err == nil {
		t.Fatal("unknown action accepted")
	}
}

func TestMsadsCLITokensOnlyFromEnvironment(t *testing.T) {
	t.Setenv("MSADS_ACCESS_TOKEN", "")
	t.Setenv("MSADS_DEVELOPER_TOKEN", "")
	err := (msadsTool{}).Run([]string{"--action", "list_accounts"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "MSADS_ACCESS_TOKEN") {
		t.Fatalf("error = %v", err)
	}
	for _, flag := range []string{"--access-token", "--developer-token"} {
		if err := (msadsTool{}).Run([]string{"--action", "list_accounts", flag, "x"}, io.Discard, io.Discard); err == nil {
			t.Fatalf("a %s flag was accepted", flag)
		}
	}
	var out bytes.Buffer
	if err := (msadsTool{}).Run([]string{"--action", "list_report_options"}, &out, io.Discard); err != nil || !strings.Contains(out.String(), "3 report type(s)") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestPlannerKnowsMsadsModule(t *testing.T) {
	if got := plannerAgentForModule("evumsads"); got != "msads" {
		t.Fatalf("agent for evumsads = %q", got)
	}
	tools, err := loadPlannerTools("evumsads")
	if err != nil || len(tools) != 1 || tools[0].Name != "run_msads" {
		t.Fatalf("loadPlannerTools(evumsads) = %v, %v", tools, err)
	}
	for _, property := range []string{"action", "account_id", "report_type", "columns", "aggregation", "date_preset", "compare_since", "output", "output_dir"} {
		if !plannerToolHasProperty(tools[0], property) || !toolRequiresProperty(tools[0], property) {
			t.Fatalf("schema property %q missing or not required", property)
		}
	}
	var out strings.Builder
	call := plannerOutput{Name: "run_msads", Arguments: `{"action":"get_report","account_id":"123456789","object_type":null,"campaign_id":null,"adgroup_id":null,"campaign_type":null,"report_type":"campaign","columns":"CampaignName,Clicks","aggregation":"daily","date_preset":"last_7d","since":null,"until":null,"compare_since":null,"compare_until":null,"campaign_ids":null,"max_rows":null,"output":null,"output_dir":null}`}
	if err := printSuggestion(&out, call); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Suggested agent: msads", "Suggested module: evumsads", "--module evumsads", "--report-type 'campaign'", "--aggregation 'daily'", "--columns 'CampaignName,Clicks'"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("suggestion missing %q:\n%s", want, out.String())
		}
	}
}

func TestMsadsCapabilityAdvertisedOnlyWithBothTokens(t *testing.T) {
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
	t.Setenv("MSADS_ACCESS_TOKEN", msadsTestToken)
	t.Setenv("MSADS_DEVELOPER_TOKEN", "")
	if strings.Contains(list(), `"evumsads"`) {
		t.Fatal("evumsads advertised without the developer token")
	}
	t.Setenv("MSADS_DEVELOPER_TOKEN", msadsTestDev)
	body := list()
	if !strings.Contains(body, `"evumsads"`) || strings.Contains(body, msadsTestToken) || strings.Contains(body, msadsTestDev) {
		t.Fatal("evumsads not advertised, or a credential leaked")
	}
}

func TestMsadsServerJobReturnsInlineJSON(t *testing.T) {
	useMockMsads(t)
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
		_ = writer.WriteField("module", "evumsads")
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
	options := `{"action":"list_objects","account_id":"123456789","object_type":"campaigns","campaign_id":null,"adgroup_id":null,"campaign_type":null,"report_type":null,"columns":null,"aggregation":null,"date_preset":null,"since":null,"until":null,"compare_since":null,"compare_until":null,"campaign_ids":null,"max_rows":null,"output":null,"output_dir":null}`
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
		bad := submit(strings.Replace(options, `"output_dir":null`, `"output_dir":null,"method":"POST"`, 1))
		defer bad.Body.Close()
		if bad.StatusCode != http.StatusBadRequest {
			t.Fatalf("unknown option status = %d, want 400", bad.StatusCode)
		}
		return
	}
	t.Fatal("job did not finish")
}
