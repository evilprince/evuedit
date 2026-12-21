package evumsads

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testToken = "msads-access-token-123456"
	testDev   = "msads-developer-token-1234"
)

type seenRequest struct {
	path    string
	headers http.Header
	body    map[string]any
}

type fixture struct {
	agent  *Agent
	client *Client
	server *httptest.Server
	seen   *[]seenRequest
	count  *int32
	// handler may be replaced after creation, e.g. to use the server URL.
	handler *func(w http.ResponseWriter, r *http.Request, body map[string]any)
	// downloads maps a report request ID to the ZIP served for it.
	downloads map[string][]byte
}

func zipOf(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte(content))
	_ = w.Close()
	return buf.Bytes()
}

// newFixture serves handler for API calls; /download serves the given zip.
func newFixture(t *testing.T, accounts []string, customer string, handler func(w http.ResponseWriter, r *http.Request, body map[string]any), download []byte) fixture {
	t.Helper()
	var count int32
	var seen []seenRequest
	current := handler
	downloads := map[string][]byte{}
	mux := http.NewServeMux()
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("DeveloperToken") != "" {
			t.Error("credentials were sent to the download address")
		}
		if data, ok := downloads[r.URL.Query().Get("rid")]; ok {
			_, _ = w.Write(data)
			return
		}
		_, _ = w.Write(download)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&count, 1)
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		raw, _ := io.ReadAll(r.Body)
		body := map[string]any{}
		_ = json.Unmarshal(raw, &body)
		seen = append(seen, seenRequest{r.URL.Path, r.Header.Clone(), body})
		current(w, r, body)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := NewClientWithHTTPClient(server.Client(), server.URL, testDev, testToken, customer, accounts)
	client.backoff = time.Millisecond
	client.pollEvery = time.Millisecond
	client.pollTotal = 2 * time.Second
	agent := NewAgent(client)
	agent.now = func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) }
	return fixture{agent, client, server, &seen, &count, &current, downloads}
}

func (f fixture) call(name, args string) (string, error) {
	out, err := f.agent.Call(context.Background(), name, json.RawMessage(args))
	return string(out), err
}

func reportHandler(f *fixture, csvFor func(start any) string, pendingPolls int32) func(http.ResponseWriter, *http.Request, map[string]any) {
	var polls int32
	return func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/GenerateReport/Submit"):
			request, _ := body["ReportRequest"].(map[string]any)
			start := request["Time"].(map[string]any)["CustomDateRangeStart"]
			rid := "rid-current"
			if m, ok := start.(map[string]any); ok && m["Month"].(float64) == 11 {
				rid = "rid-previous"
			}
			_, _ = w.Write([]byte(`{"ReportRequestId":"` + rid + `"}`))
		case strings.HasSuffix(r.URL.Path, "/GenerateReport/Poll"):
			if atomic.AddInt32(&polls, 1) <= pendingPolls {
				_, _ = w.Write([]byte(`{"ReportRequestStatus":{"Status":"Pending","ReportDownloadUrl":null}}`))
				return
			}
			rid := body["ReportRequestId"].(string)
			_, _ = w.Write([]byte(`{"ReportRequestStatus":{"Status":"Success","ReportDownloadUrl":"` + f.server.URL + `/download?sig=SECRETSIG&rid=` + rid + `"}}`))
		}
	}
}

func TestReportFlowRequestShapeHeadersAndRows(t *testing.T) {
	csv := "\"CampaignId\",\"CampaignName\",\"Clicks\",\"Spend\"\n\"111\",\"Spring\",\"35\",\"12.50\"\n\"222\",\"Summer\",\"5\",\"1.25\"\n\n\"@2026 Microsoft Corporation. All rights reserved. \"\n"
	f := newFixture(t, nil, "5555", nil, zipOf(t, "report.csv", csv))
	*f.handler = reportHandler(&f, nil, 2)
	out, err := f.call("get_report", `{"account_id":"123456789","report_type":"campaign","columns":"CampaignId,CampaignName,Clicks,Spend","since":"2026-12-01","until":"2026-12-07"}`)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Rows []map[string]string `json:"rows"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Rows) != 2 || result.Rows[0]["CampaignName"] != "Spring" || result.Rows[1]["Spend"] != "1.25" {
		t.Fatalf("rows = %v err=%v\n%s", result.Rows, err, out)
	}
	if strings.Contains(out, "SECRETSIG") || strings.Contains(out, testToken) {
		t.Fatal("secret leaked in output")
	}
	submit := (*f.seen)[0]
	if !strings.HasSuffix(submit.path, "/Reporting/v13/GenerateReport/Submit") {
		t.Fatalf("path = %s", submit.path)
	}
	h := submit.headers
	if h.Get("Authorization") != "Bearer "+testToken || h.Get("DeveloperToken") != testDev || h.Get("CustomerId") != "5555" || h.Get("CustomerAccountId") != "123456789" {
		t.Fatalf("headers = %v", h)
	}
	request := submit.body["ReportRequest"].(map[string]any)
	if request["Type"] != "CampaignPerformanceReportRequest" || request["Aggregation"] != "Summary" || request["FormatVersion"] != "2.0" || request["ExcludeReportFooter"] != true {
		t.Fatalf("request = %v", request)
	}
	period := request["Time"].(map[string]any)
	if _, hasPreset := period["PredefinedTime"]; hasPreset {
		t.Fatal("PredefinedTime must not be set with a custom range")
	}
	if start := period["CustomDateRangeStart"].(map[string]any); start["Day"] != float64(1) || start["Month"] != float64(12) || start["Year"] != float64(2026) {
		t.Fatalf("start = %v", start)
	}
	scope := request["Scope"].(map[string]any)
	if ids := scope["AccountIds"].([]any); len(ids) != 1 || ids[0] != "123456789" {
		t.Fatalf("scope = %v", scope)
	}
}

func TestDailyAddsTimePeriodAndEmptyReport(t *testing.T) {
	f := newFixture(t, nil, "5555", func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		if strings.HasSuffix(r.URL.Path, "/Submit") {
			request := body["ReportRequest"].(map[string]any)
			cols := request["Columns"].([]any)
			if cols[0] != "TimePeriod" || request["Aggregation"] != "Daily" {
				t.Errorf("columns = %v aggregation = %v", cols, request["Aggregation"])
			}
			_, _ = w.Write([]byte(`{"ReportRequestId":"rid"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ReportRequestStatus":{"Status":"Success","ReportDownloadUrl":null}}`))
	}, nil)
	out, err := f.call("get_report", `{"account_id":"123456789","report_type":"adgroup","aggregation":"daily","date_preset":"last_7d"}`)
	if err != nil || !strings.Contains(out, `"rowCount":0`) {
		t.Fatalf("out=%s err=%v", out, err)
	}
}

func TestPollTimeoutAndFailedStatus(t *testing.T) {
	status := "Pending"
	f := newFixture(t, nil, "5555", func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		if strings.HasSuffix(r.URL.Path, "/Submit") {
			_, _ = w.Write([]byte(`{"ReportRequestId":"rid-77"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ReportRequestStatus":{"Status":"` + status + `"}}`))
	}, nil)
	f.client.pollTotal = 30 * time.Millisecond
	_, err := f.call("get_report", `{"account_id":"123456789","report_type":"campaign"}`)
	if err == nil || !strings.Contains(err.Error(), "rid-77") || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("err = %v", err)
	}
	status = "Error"
	_, err = f.call("get_report", `{"account_id":"123456789","report_type":"campaign"}`)
	if err == nil || !strings.Contains(err.Error(), "could not build") {
		t.Fatalf("err = %v", err)
	}
}

func TestRejectedInputsSendNoRequest(t *testing.T) {
	f := newFixture(t, nil, "5555", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) { _, _ = w.Write([]byte(`{}`)) }, nil)
	bad := map[string]string{
		"get_report|bad account":        `{"account_id":"abc","report_type":"campaign"}`,
		"get_report|bad type":           `{"account_id":"123456789","report_type":"searchquery"}`,
		"get_report|unknown column":     `{"account_id":"123456789","report_type":"campaign","columns":"CampaignId,Clicks,Password"}`,
		"get_report|no statistic":       `{"account_id":"123456789","report_type":"campaign","columns":"CampaignId,CampaignName"}`,
		"get_report|no attribute":       `{"account_id":"123456789","report_type":"campaign","columns":"Clicks,Spend"}`,
		"get_report|timeperiod summary": `{"account_id":"123456789","report_type":"campaign","columns":"TimePeriod,CampaignId,Clicks"}`,
		"get_report|bad aggregation":    `{"account_id":"123456789","report_type":"campaign","aggregation":"hourly"}`,
		"get_report|preset and since":   `{"account_id":"123456789","report_type":"campaign","date_preset":"last_7d","since":"2026-12-01"}`,
		"get_report|future":             `{"account_id":"123456789","report_type":"campaign","since":"2026-12-01","until":"2027-01-01"}`,
		"get_report|too long":           `{"account_id":"123456789","report_type":"campaign","since":"2025-01-01","until":"2026-12-01"}`,
		"get_report|bad date":           `{"account_id":"123456789","report_type":"campaign","since":"12/01/2026"}`,
		"get_report|bad campaign ids":   `{"account_id":"123456789","report_type":"campaign","campaign_ids":"1;2"}`,
		"get_report|max rows":           `{"account_id":"123456789","report_type":"campaign","max_rows":99999}`,
		"get_report|unknown field":      `{"account_id":"123456789","report_type":"campaign","method":"DELETE"}`,
		"list_objects|bad type":         `{"account_id":"123456789","object_type":"users"}`,
		"list_objects|adgroups no id":   `{"account_id":"123456789","object_type":"adgroups"}`,
		"list_objects|ads no id":        `{"account_id":"123456789","object_type":"ads"}`,
		"list_objects|bad ctype":        `{"account_id":"123456789","object_type":"campaigns","campaign_type":"Search;drop"}`,
		"compare_periods|missing":       `{"account_id":"123456789","report_type":"campaign","since":"2026-12-01","until":"2026-12-07"}`,
		"delete_campaign|unknown":       `{}`,
	}
	for name, args := range bad {
		if _, err := f.call(strings.Split(name, "|")[0], args); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if *f.count != 0 {
		t.Fatalf("%d request(s) were sent for invalid input", *f.count)
	}
	noCustomer := newFixture(t, nil, "", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {}, nil)
	if _, err := noCustomer.call("get_report", `{"account_id":"123456789","report_type":"campaign"}`); err == nil || !strings.Contains(err.Error(), "MSADS_CUSTOMER_ID") {
		t.Fatalf("err = %v", err)
	}
	if *noCustomer.count != 0 {
		t.Fatal("request sent without customer id")
	}
}

func TestAccountAllowList(t *testing.T) {
	f := newFixture(t, []string{"123456789"}, "5555", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{"Campaigns":[]}`))
	}, nil)
	if _, err := f.call("list_objects", `{"account_id":"999999999","object_type":"campaigns"}`); err == nil || !strings.Contains(err.Error(), "MSADS_ACCOUNT_IDS") {
		t.Fatalf("err = %v", err)
	}
	if _, err := f.call("list_objects", `{"account_id":"123456789","object_type":"campaigns"}`); err != nil {
		t.Fatal(err)
	}
	if (*f.seen)[0].body["AccountId"] != "123456789" || !strings.HasSuffix((*f.seen)[0].path, "/CampaignManagement/v13/Campaigns/QueryByAccountId") {
		t.Fatalf("%+v", (*f.seen)[0])
	}
}

func TestListAccountsUsesUserThenSearchWithoutCustomerHeaders(t *testing.T) {
	f := newFixture(t, nil, "5555", func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		if strings.HasSuffix(r.URL.Path, "/User/Query") {
			_, _ = w.Write([]byte(`{"User":{"Id":"77777777777777777"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"Accounts":[{"Id":"1","Name":"Main"}]}`))
	}, nil)
	out, err := f.call("list_accounts", `{}`)
	if err != nil || !strings.Contains(out, "Main") {
		t.Fatalf("out=%s err=%v", out, err)
	}
	search := (*f.seen)[1]
	predicate := search.body["Predicates"].([]any)[0].(map[string]any)
	if predicate["Field"] != "UserId" || predicate["Value"] != "77777777777777777" {
		t.Fatalf("predicate = %v", predicate)
	}
	for _, request := range *f.seen {
		if request.headers.Get("CustomerId") != "" || request.headers.Get("CustomerAccountId") != "" {
			t.Fatalf("customer headers sent to customer management: %v", request.headers)
		}
	}
}

func TestErrorShapesRetriesAndRedaction(t *testing.T) {
	var calls int32
	f := newFixture(t, nil, "5555", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"OperationErrors":[{"Code":117,"ErrorCode":"CallRateExceeded","Message":"too many calls"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"Campaigns":[{"Name":"` + testToken + `"}]}`))
	}, nil)
	out, err := f.call("list_objects", `{"account_id":"123456789","object_type":"campaigns"}`)
	if err != nil || strings.Contains(out, testToken) || !strings.Contains(out, "REDACTED") {
		t.Fatalf("out=%s err=%v", out, err)
	}
	if *f.count != 3 {
		t.Fatalf("requests = %d, want 3", *f.count)
	}
	f = newFixture(t, nil, "5555", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"BatchErrors":[{"ErrorCode":"InvalidCredentials","Message":"bad token ` + testToken + `"}]}`))
	}, nil)
	_, err = f.call("list_objects", `{"account_id":"123456789","object_type":"campaigns"}`)
	if err == nil || !strings.Contains(err.Error(), "InvalidCredentials") || strings.Contains(err.Error(), testToken) {
		t.Fatalf("err = %v", err)
	}
	if *f.count != 1 {
		t.Fatalf("a non-transient error was retried (%d)", *f.count)
	}
	f = newFixture(t, nil, "5555", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`plain text failure`))
	}, nil)
	_, err = f.call("list_objects", `{"account_id":"123456789","object_type":"campaigns"}`)
	if err == nil || !strings.Contains(err.Error(), "MSADS_ACCESS_TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

func TestRefreshOnceInMemory(t *testing.T) {
	var apiCalls, tokenCalls int32
	f := newFixture(t, nil, "5555", func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		atomic.AddInt32(&apiCalls, 1)
		if r.Header.Get("Authorization") != "Bearer new-access-token-999" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"Message":"expired"}`))
			return
		}
		_, _ = w.Write([]byte(`{"Campaigns":[]}`))
	}, nil)
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&tokenCalls, 1)
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "old-refresh-token-1" || r.Form.Get("client_id") != "cid" {
			t.Errorf("form = %v", r.Form)
		}
		_, _ = w.Write([]byte(`{"access_token":"new-access-token-999","refresh_token":"new-refresh-token-2"}`))
	}))
	defer tokens.Close()
	f.client.EnableRefresh(tokens.URL, "cid", "", "old-refresh-token-1")
	for i := 0; i < 2; i++ {
		if _, err := f.call("list_objects", `{"account_id":"123456789","object_type":"campaigns"}`); err != nil {
			t.Fatal(err)
		}
	}
	if tokenCalls != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", tokenCalls)
	}
}

func TestDownloadAddressChecks(t *testing.T) {
	client := NewClientWithHTTPClient(http.DefaultClient, "http://127.0.0.1:1", testDev, testToken, "1", nil)
	real, _ := NewClientFromEnvForTest(t)
	for _, bad := range []string{"file:///etc/passwd", "https://user:pw@download.microsoft.com/x", "https://evil.example.com/x.zip", "https://microsoft.com.evil.example/x", "http://download.microsoft.com/x"} {
		if _, err := real.Download(context.Background(), bad); err == nil || !strings.Contains(err.Error(), "unexpected address") {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
	_ = client
}

// NewClientFromEnvForTest builds the production client (real host rules) from fake env values.
func NewClientFromEnvForTest(t *testing.T) (*Client, error) {
	t.Setenv("MSADS_ACCESS_TOKEN", testToken)
	t.Setenv("MSADS_DEVELOPER_TOKEN", testDev)
	t.Setenv("MSADS_CUSTOMER_ID", "5555")
	return NewClientFromEnv()
}

func TestEnvConfigAndSandbox(t *testing.T) {
	t.Setenv("MSADS_ACCESS_TOKEN", "")
	t.Setenv("MSADS_DEVELOPER_TOKEN", "")
	if Configured() {
		t.Fatal("Configured() true without tokens")
	}
	if _, err := NewClientFromEnv(); err == nil || !strings.Contains(err.Error(), "MSADS_ACCESS_TOKEN") {
		t.Fatalf("err = %v", err)
	}
	c, err := NewClientFromEnvForTest(t)
	if err != nil || c.hosts[ServiceReporting] != "https://reporting.api.bingads.microsoft.com" || c.hosts[ServiceClientCent] != "https://clientcenter.api.bingads.microsoft.com" {
		t.Fatalf("hosts = %v err=%v", c.hosts, err)
	}
	t.Setenv("MSADS_SANDBOX", "true")
	c, _ = NewClientFromEnv()
	if c.hosts[ServiceCampaign] != "https://campaign.api.sandbox.bingads.microsoft.com" {
		t.Fatalf("sandbox host = %v", c.hosts)
	}
	t.Setenv("MSADS_ACCOUNT_IDS", "abc")
	if _, err := NewClientFromEnv(); err == nil {
		t.Fatal("bad account list accepted")
	}
	t.Setenv("MSADS_ACCOUNT_IDS", "")
	t.Setenv("MSADS_CUSTOMER_ID", "x1")
	if _, err := NewClientFromEnv(); err == nil {
		t.Fatal("bad customer id accepted")
	}
}

func TestComparePeriods(t *testing.T) {
	current := "\"CampaignId\",\"Clicks\",\"Spend\"\n\"111\",\"50\",\"100.00\"\n"
	previous := "\"CampaignId\",\"Clicks\",\"Spend\"\n\"111\",\"40\",\"80.00\"\n\"222\",\"5\",\"1.00\"\n"
	f := newFixture(t, nil, "5555", nil, nil)
	*f.handler = reportHandler(&f, nil, 0)
	f.downloads["rid-current"] = zipOf(t, "c.csv", current)
	f.downloads["rid-previous"] = zipOf(t, "p.csv", previous)
	out, err := f.call("compare_periods", `{"account_id":"123456789","report_type":"campaign","columns":"CampaignName,Clicks,Spend","since":"2026-12-01","until":"2026-12-14","compare_since":"2026-11-17","compare_until":"2026-11-30"}`)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Changes []struct {
			Key     map[string]string             `json:"key"`
			Metrics map[string]map[string]float64 `json:"metrics"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Changes) != 2 {
		t.Fatalf("%v\n%s", err, out)
	}
	first := result.Changes[0]
	if first.Key["CampaignId"] != "111" || first.Metrics["Spend"]["change"] != 20 || first.Metrics["Spend"]["changePercent"] != 25 || first.Metrics["Clicks"]["change"] != 10 {
		t.Fatalf("first = %+v", first)
	}
	if _, has := result.Changes[1].Metrics["Spend"]["current"]; has {
		t.Fatal("a campaign missing from the current period got a current value")
	}
}

func TestZipSafetyAndCSVParsing(t *testing.T) {
	big := strings.Repeat("A", maxUnzippedSize+10)
	f := newFixture(t, nil, "5555", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {}, zipOf(t, "x.csv", big))
	if _, err := f.client.Download(context.Background(), f.server.URL+"/download"); err == nil || !strings.Contains(err.Error(), "unpacked report is larger") {
		t.Fatalf("err = %v", err)
	}
	f2 := newFixture(t, nil, "5555", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {}, []byte("not a zip"))
	if _, err := f2.client.Download(context.Background(), f2.server.URL+"/download"); err == nil || !strings.Contains(err.Error(), "not a ZIP") {
		t.Fatalf("err = %v", err)
	}
	result, err := parseCSV([]byte("\xef\xbb\xbf\"Name\",\"Clicks\"\r\n\"a, b\",\"1\"\r\n\"@2026 Microsoft\"\r\n"))
	if err != nil || len(result.rows) != 1 || result.rows[0]["Name"] != "a, b" {
		t.Fatalf("rows = %v err=%v", result.rows, err)
	}
}

func TestPostRejectsUnsafePathsAndTools(t *testing.T) {
	f := newFixture(t, nil, "5555", func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {}, nil)
	for _, path := range []string{"../x", "A/b?c=1", "A//b", "", "A b"} {
		if _, err := f.client.Post(context.Background(), ServiceCampaign, path, "", map[string]any{}); err == nil {
			t.Errorf("path %q accepted", path)
		}
	}
	if _, err := f.client.Post(context.Background(), "evil", "A/b", "", map[string]any{}); err == nil {
		t.Error("unknown service accepted")
	}
	out, err := f.call("list_report_options", `{}`)
	if err != nil || !strings.Contains(out, `"keyword"`) || !strings.Contains(out, "Impressions") {
		t.Fatalf("%v %s", err, out)
	}
	if *f.count != 0 {
		t.Fatal("requests sent")
	}
	for _, definition := range f.agent.ToolDefinitions() {
		var schema map[string]any
		if err := json.Unmarshal(definition.Parameters, &schema); err != nil || schema["additionalProperties"] != false {
			t.Errorf("%s schema: %v", definition.Name, err)
		}
		for _, banned := range []string{"create", "update", "delete", "pause", "set_", "post", "upload"} {
			if strings.Contains(definition.Name, banned) {
				t.Errorf("write-like tool %s", definition.Name)
			}
		}
	}
}
