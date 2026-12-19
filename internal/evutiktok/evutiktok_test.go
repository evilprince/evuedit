package evutiktok

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "tt-secret-token-123456"

type recorded struct {
	path  string
	query map[string]string
	token string
}

// mock serves handler and records every request. It returns the agent and a counter.
func mock(t *testing.T, ids []string, handler func(w http.ResponseWriter, r *http.Request)) (*Agent, *int32, *[]recorded) {
	t.Helper()
	var count int32
	var seen []recorded
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&count, 1)
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		q := map[string]string{}
		for key, values := range r.URL.Query() {
			q[key] = values[0]
		}
		seen = append(seen, recorded{r.URL.Path, q, r.Header.Get("Access-Token")})
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	client := NewClientWithHTTPClient(server.Client(), server.URL+"/open_api/v1.3", testToken, ids)
	client.backoff = time.Millisecond
	agent := NewAgent(client)
	agent.now = func() time.Time { return time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC) }
	return agent, &count, &seen
}

func ok(data string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"message":"OK","request_id":"req-1","data":` + data + `}`))
	}
}

func call(agent *Agent, name, args string) (string, error) {
	out, err := agent.Call(context.Background(), name, json.RawMessage(args))
	return string(out), err
}

func TestInsightsRequestShapeAndTokenHeader(t *testing.T) {
	agent, _, seen := mock(t, nil, ok(`{"list":[{"dimensions":{"campaign_id":"1800000000000000001"},"metrics":{"spend":"12.5"}}],"page_info":{"total_number":1}}`))
	out, err := call(agent, "get_insights", `{"advertiser_id":"7000000000001","metrics":"spend,clicks","time_granularity":"day","date_preset":"last_7d"}`)
	if err != nil {
		t.Fatal(err)
	}
	got := (*seen)[0]
	if got.path != "/open_api/v1.3/report/integrated/get/" || got.token != testToken {
		t.Fatalf("path=%s token=%q", got.path, got.token)
	}
	for key, want := range map[string]string{
		"advertiser_id": "7000000000001", "service_type": "AUCTION", "report_type": "BASIC", "data_level": "AUCTION_CAMPAIGN",
		"dimensions": `["campaign_id","stat_time_day"]`, "metrics": `["spend","clicks"]`, "start_date": "2026-12-08", "end_date": "2026-12-14",
	} {
		if got.query[key] != want {
			t.Errorf("%s = %q, want %q", key, got.query[key], want)
		}
	}
	for key, value := range got.query {
		if strings.Contains(value, testToken) {
			t.Errorf("token in query %s", key)
		}
	}
	if !strings.Contains(out, "1800000000000000001") {
		t.Fatalf("64-bit id was altered: %s", out)
	}
}

func TestHTTP200WithErrorCodeIsAnError(t *testing.T) {
	agent, _, _ := mock(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":40100,"message":"Access token is invalid ` + testToken + `","request_id":"req-9"}`))
	})
	_, err := call(agent, "get_advertiser_info", `{"advertiser_id":"7000000000001"}`)
	if err == nil || !strings.Contains(err.Error(), "40100") || !strings.Contains(err.Error(), "TIKTOK_ACCESS_TOKEN") || !strings.Contains(err.Error(), "req-9") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatal("token leaked in error")
	}
}

func TestRetriesOnlyTransientCodes(t *testing.T) {
	var calls int32
	agent, count, _ := mock(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			_, _ = w.Write([]byte(`{"code":40301,"message":"Too many requests"}`))
			return
		}
		ok(`{"list":[]}`)(w, nil)
	})
	if _, err := call(agent, "get_advertiser_info", `{"advertiser_id":"7000000000001"}`); err != nil {
		t.Fatal(err)
	}
	if *count != 3 {
		t.Fatalf("requests = %d, want 3", *count)
	}
	agent, count, _ = mock(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":40002,"message":"bad param"}`))
	})
	if _, err := call(agent, "get_advertiser_info", `{"advertiser_id":"7000000000001"}`); err == nil {
		t.Fatal("expected error")
	}
	if *count != 1 {
		t.Fatalf("a non-transient error was retried (%d requests)", *count)
	}
}

func TestHTTPErrorStatusAndTokenRedactionInData(t *testing.T) {
	agent, _, _ := mock(t, nil, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":40101,"message":"no permission"}`))
	})
	_, err := call(agent, "get_advertiser_info", `{"advertiser_id":"7000000000001"}`)
	if err == nil || !strings.Contains(err.Error(), "permission") {
		t.Fatalf("error = %v", err)
	}
	agent, _, _ = mock(t, nil, ok(`{"list":[{"note":"`+testToken+`"}]}`))
	out, err := call(agent, "get_advertiser_info", `{"advertiser_id":"7000000000001"}`)
	if err != nil || strings.Contains(out, testToken) || !strings.Contains(out, "REDACTED") {
		t.Fatalf("out=%s err=%v", out, err)
	}
}

func TestAdvertiserAllowList(t *testing.T) {
	agent, count, seen := mock(t, []string{"7000000000001"}, ok(`{"list":[]}`))
	if _, err := call(agent, "get_advertiser_info", `{"advertiser_id":"7000000000999"}`); err == nil || !strings.Contains(err.Error(), "TIKTOK_ADVERTISER_IDS") {
		t.Fatalf("error = %v", err)
	}
	if *count != 0 {
		t.Fatal("request sent for a disallowed advertiser")
	}
	if _, err := call(agent, "list_advertisers", `{}`); err != nil {
		t.Fatal(err)
	}
	if (*seen)[0].query["advertiser_ids"] != `["7000000000001"]` {
		t.Fatalf("advertiser_ids = %q", (*seen)[0].query["advertiser_ids"])
	}
	open, _, _ := mock(t, nil, ok(`{}`))
	if _, err := call(open, "list_advertisers", `{}`); err == nil || !strings.Contains(err.Error(), "TIKTOK_ADVERTISER_IDS") {
		t.Fatalf("error = %v", err)
	}
}

func TestRejectedInputsSendNoRequest(t *testing.T) {
	agent, count, _ := mock(t, nil, ok(`{"list":[]}`))
	bad := map[string]string{
		"get_insights|bad advertiser":      `{"advertiser_id":"abc"}`,
		"get_insights|unknown metric":      `{"advertiser_id":"7000000000001","metrics":"spend,secret_metric"}`,
		"get_insights|bad level":           `{"advertiser_id":"7000000000001","data_level":"RESERVATION_AD"}`,
		"get_insights|bad granularity":     `{"advertiser_id":"7000000000001","time_granularity":"week"}`,
		"get_insights|bad breakdown":       `{"advertiser_id":"7000000000001","breakdowns":"search_terms"}`,
		"get_insights|lifetime with dates": `{"advertiser_id":"7000000000001","time_granularity":"lifetime","since":"2026-12-01"}`,
		"get_insights|preset and since":    `{"advertiser_id":"7000000000001","date_preset":"last_7d","since":"2026-12-01"}`,
		"get_insights|future end":          `{"advertiser_id":"7000000000001","since":"2026-12-01","until":"2027-01-01"}`,
		"get_insights|too long":            `{"advertiser_id":"7000000000001","since":"2025-01-01","until":"2026-12-01"}`,
		"get_insights|reversed":            `{"advertiser_id":"7000000000001","since":"2026-12-10","until":"2026-12-01"}`,
		"get_insights|bad date":            `{"advertiser_id":"7000000000001","since":"12/01/2026"}`,
		"get_insights|bad campaign id":     `{"advertiser_id":"7000000000001","campaign_ids":"1,2"}`,
		"get_insights|page size":           `{"advertiser_id":"7000000000001","page_size":5000}`,
		"get_insights|unknown field":       `{"advertiser_id":"7000000000001","method":"POST"}`,
		"list_objects|bad type":            `{"advertiser_id":"7000000000001","object_type":"users"}`,
		"list_objects|status on ads":       `{"advertiser_id":"7000000000001","object_type":"ads","status":"ENABLE"}`,
		"list_objects|bad field":           `{"advertiser_id":"7000000000001","object_type":"ads","fields":"ad_id;drop"}`,
		"compare_periods|missing":          `{"advertiser_id":"7000000000001","since":"2026-12-01","until":"2026-12-07"}`,
		"nope|unknown tool":                `{}`,
	}
	for name, args := range bad {
		tool := strings.Split(name, "|")[0]
		if _, err := call(agent, tool, args); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if *count != 0 {
		t.Fatalf("%d request(s) were sent for invalid input", *count)
	}
}

func TestMetricsCatalogAndDefaults(t *testing.T) {
	agent, count, seen := mock(t, nil, ok(`{"list":[]}`))
	out, err := call(agent, "list_report_options", `{}`)
	if err != nil || !strings.Contains(out, "spend") || !strings.Contains(out, "AUCTION_AD") {
		t.Fatalf("out=%s err=%v", out, err)
	}
	if *count != 0 {
		t.Fatal("list_report_options made an API call")
	}
	if _, err := call(agent, "get_insights", `{"advertiser_id":"7000000000001","data_level":"AUCTION_ADVERTISER","time_granularity":"lifetime"}`); err != nil {
		t.Fatal(err)
	}
	q := (*seen)[0].query
	if q["query_lifetime"] != "true" || q["start_date"] != "" || q["dimensions"] != `["advertiser_id"]` || q["metrics"] != `["spend","impressions","clicks","ctr","cpc","cpm"]` {
		t.Fatalf("query = %v", q)
	}
	seenKeys := map[string]bool{}
	for _, metric := range metricCatalog {
		if seenKeys[metric.Key] {
			t.Errorf("duplicate metric %s", metric.Key)
		}
		seenKeys[metric.Key] = true
	}
	for _, metric := range defaultMetrics {
		if !seenKeys[metric] {
			t.Errorf("default metric %s not in catalog", metric)
		}
	}
}

func TestDatePresets(t *testing.T) {
	agent, _, _ := mock(t, nil, ok(`{}`))
	cases := map[string][2]string{
		"last_7d":      {"2026-12-08", "2026-12-14"},
		"last_30d":     {"2026-11-15", "2026-12-14"},
		"this_month":   {"2026-12-01", "2026-12-15"},
		"last_month":   {"2026-11-01", "2026-11-30"},
		"year_to_date": {"2026-01-01", "2026-12-15"},
	}
	for preset, want := range cases {
		got, err := agent.resolveRange(preset, "", "")
		if err != nil || got.label()["since"] != want[0] || got.label()["until"] != want[1] {
			t.Errorf("%s = %v, %v; want %v", preset, got.label(), err, want)
		}
	}
}

func TestListObjectsFilters(t *testing.T) {
	agent, _, seen := mock(t, nil, ok(`{"list":[]}`))
	if _, err := call(agent, "list_objects", `{"advertiser_id":"7000000000001","object_type":"campaigns","status":"ENABLE","page_size":50}`); err != nil {
		t.Fatal(err)
	}
	if got := (*seen)[0]; got.path != "/open_api/v1.3/campaign/get/" || got.query["filtering"] != `{"status":"CAMPAIGN_STATUS_ENABLE"}` || got.query["page_size"] != "50" {
		t.Fatalf("%+v", got)
	}
	if _, err := call(agent, "list_objects", `{"advertiser_id":"7000000000001","object_type":"ads","adgroup_ids":"1800000000000000002"}`); err != nil {
		t.Fatal(err)
	}
	got := (*seen)[1]
	if got.path != "/open_api/v1.3/ad/get/" || !strings.Contains(got.query["filtering"], `"primary_status":"STATUS_ALL"`) || !strings.Contains(got.query["filtering"], `"adgroup_ids":["1800000000000000002"]`) {
		t.Fatalf("%+v", got)
	}
}

func TestComparePeriods(t *testing.T) {
	agent, count, _ := mock(t, nil, func(w http.ResponseWriter, r *http.Request) {
		spend := "100.00"
		if r.URL.Query().Get("start_date") == "2026-11-17" {
			spend = "80.00"
		}
		ok(`{"list":[{"dimensions":{"campaign_id":"111111"},"metrics":{"spend":"`+spend+`"}}],"page_info":{"total_number":1}}`)(w, r)
	})
	out, err := call(agent, "compare_periods", `{"advertiser_id":"7000000000001","metrics":"spend","since":"2026-12-01","until":"2026-12-14","compare_since":"2026-11-17","compare_until":"2026-11-30"}`)
	if err != nil {
		t.Fatal(err)
	}
	if *count != 2 {
		t.Fatalf("requests = %d", *count)
	}
	var result struct {
		Changes []struct {
			Metrics map[string]map[string]float64 `json:"metrics"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Changes) != 1 {
		t.Fatalf("%v %s", err, out)
	}
	spend := result.Changes[0].Metrics["spend"]
	if spend["current"] != 100 || spend["previous"] != 80 || spend["change"] != 20 || spend["changePercent"] != 25 {
		t.Fatalf("spend = %v", spend)
	}
}

func TestSafeEndpointAndEnvConfig(t *testing.T) {
	client := NewClientWithHTTPClient(http.DefaultClient, "http://127.0.0.1:1", testToken, nil)
	for _, endpoint := range []string{"../etc", "a/b?x=1", "Report/Get", "a//b", ""} {
		if _, err := client.Get(context.Background(), endpoint, nil); err == nil || !strings.Contains(err.Error(), "invalid TikTok API endpoint") {
			t.Errorf("endpoint %q accepted: %v", endpoint, err)
		}
	}
	t.Setenv("TIKTOK_ACCESS_TOKEN", "")
	if Configured() {
		t.Fatal("Configured() true without token")
	}
	if _, err := NewClientFromEnv(); err == nil || !strings.Contains(err.Error(), "TIKTOK_ACCESS_TOKEN") {
		t.Fatalf("error = %v", err)
	}
	t.Setenv("TIKTOK_ACCESS_TOKEN", testToken)
	t.Setenv("TIKTOK_ADVERTISER_IDS", "7000000000001, 7000000000002,7000000000001")
	c, err := NewClientFromEnv()
	if err != nil || len(c.Advertisers()) != 2 {
		t.Fatalf("%v %v", c, err)
	}
	t.Setenv("TIKTOK_ADVERTISER_IDS", "abc")
	if _, err := NewClientFromEnv(); err == nil {
		t.Fatal("bad advertiser list accepted")
	}
}

func TestToolDefinitionsAreReadOnlyAndStrict(t *testing.T) {
	definitions := NewAgent(nil).ToolDefinitions()
	if len(definitions) != 6 {
		t.Fatalf("%d tools", len(definitions))
	}
	for _, definition := range definitions {
		var schema map[string]any
		if err := json.Unmarshal(definition.Parameters, &schema); err != nil || schema["additionalProperties"] != false {
			t.Errorf("%s: schema %v %v", definition.Name, err, schema)
		}
		for _, banned := range []string{"create", "update", "delete", "pause", "set_", "post"} {
			if strings.Contains(definition.Name, banned) {
				t.Errorf("write-like tool %s", definition.Name)
			}
		}
	}
}
