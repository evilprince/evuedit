package evulinkedin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type recorded struct {
	path, query, finder string
}

// newTestAgent returns an agent whose clock is 2026-12-15 and whose server records
// every request and answers with the next body (the last body repeats).
func newTestAgent(t *testing.T, bodies ...string) (*Agent, func() []recorded) {
	t.Helper()
	var mu sync.Mutex
	var seen []recorded
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, recorded{r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("X-RestLi-Method")})
		i := len(seen) - 1
		mu.Unlock()
		if i >= len(bodies) {
			i = len(bodies) - 1
		}
		_, _ = w.Write([]byte(bodies[i]))
	})
	agent := NewAgent(client)
	agent.now = func() time.Time { return time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC) }
	return agent, func() []recorded { mu.Lock(); defer mu.Unlock(); return append([]recorded(nil), seen...) }
}

func call(t *testing.T, agent *Agent, name, args string) (map[string]any, error) {
	t.Helper()
	data, err := agent.Call(context.Background(), name, json.RawMessage(args))
	if err != nil {
		return nil, err
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("result is not JSON: %s", data)
	}
	return parsed, nil
}

func TestListAdAccountsQuery(t *testing.T) {
	agent, requests := newTestAgent(t, `{"elements":[{"id":1}],"metadata":{"nextPageToken":"tok"}}`)
	if _, err := call(t, agent, "list_ad_accounts", `{"status":"active, draft","type":"BUSINESS","page_size":5,"page_token":"a/b+c="}`); err != nil {
		t.Fatal(err)
	}
	got := requests()[0]
	want := "q=search&search=(status:(values:List(ACTIVE,DRAFT)),type:(values:List(BUSINESS)))&pageSize=5&pageToken=a%2Fb%2Bc%3D"
	if got.path != "/rest/adAccounts" || got.query != want || got.finder != "" {
		t.Fatalf("request = %+v\nwant query %s", got, want)
	}
	if _, err := call(t, agent, "list_ad_accounts", `{}`); err != nil || requests()[1].query != "q=search" {
		t.Fatalf("plain list: %v %+v", err, requests()[1])
	}
}

func TestListObjectsPerType(t *testing.T) {
	agent, requests := newTestAgent(t, `{"elements":[]}`)
	for _, c := range []struct{ args, path, query, finder string }{
		{`{"account_id":"123456789","object_type":"campaign_groups","status":"ACTIVE"}`,
			"/rest/adAccounts/123456789/adCampaignGroups", "q=search&search=(status:(values:List(ACTIVE)))", ""},
		{`{"account_id":"urn:li:sponsoredAccount:123456789","object_type":"campaigns","status":"paused","campaign_group_id":"55555"}`,
			"/rest/adAccounts/123456789/adCampaigns", "q=search&search=(status:(values:List(PAUSED)),campaignGroup:(values:List(urn%3Ali%3AsponsoredCampaignGroup%3A55555)))", ""},
		{`{"account_id":"123456789","object_type":"creatives","campaign_id":"77777","status":"ACTIVE","page_size":50}`,
			"/rest/adAccounts/123456789/creatives", "q=criteria&intendedStatuses=List(ACTIVE)&campaigns=List(urn%3Ali%3AsponsoredCampaign%3A77777)&pageSize=50&sortOrder=ASCENDING", "FINDER"},
	} {
		before := len(requests())
		if _, err := call(t, agent, "list_objects", c.args); err != nil {
			t.Fatalf("%s: %v", c.args, err)
		}
		got := requests()[before]
		if got.path != c.path || got.query != c.query || got.finder != c.finder {
			t.Errorf("%s\n got  %+v\n want %s ? %s (%s)", c.args, got, c.path, c.query, c.finder)
		}
	}
}

func TestGetObjectAndAccountPaths(t *testing.T) {
	agent, requests := newTestAgent(t, `{"id":1,"name":"x"}`)
	for _, c := range []struct{ name, args, path string }{
		{"get_ad_account", `{"account_id":"123456789"}`, "/rest/adAccounts/123456789"},
		{"get_object", `{"account_id":"123456789","object_type":"campaigns","object_id":"4242424"}`, "/rest/adAccounts/123456789/adCampaigns/4242424"},
		{"get_object", `{"account_id":"123456789","object_type":"campaign_groups","object_id":"4242424"}`, "/rest/adAccounts/123456789/adCampaignGroups/4242424"},
		{"get_object", `{"account_id":"123456789","object_type":"creatives","object_id":"9999999"}`, "/rest/adAccounts/123456789/creatives/urn%3Ali%3AsponsoredCreative%3A9999999"},
	} {
		before := len(requests())
		if _, err := call(t, agent, c.name, c.args); err != nil {
			t.Fatalf("%s: %v", c.args, err)
		}
		if got := requests()[before]; got.path != c.path || got.query != "" {
			t.Errorf("%s got %+v, want %s", c.args, got, c.path)
		}
	}
}

const analyticsBody = `{"elements":[{"pivotValues":["urn:li:sponsoredCampaign:1"],"impressions":1000,"clicks":50,"costInLocalCurrency":"25.00","externalWebsiteConversions":5,"totalEngagements":100},
{"pivotValues":["urn:li:sponsoredCampaign:2"],"impressions":0,"clicks":0,"costInLocalCurrency":"0"}]}`

func TestGetAnalyticsRequestAndDerivedMetrics(t *testing.T) {
	agent, requests := newTestAgent(t, analyticsBody)
	result, err := call(t, agent, "get_analytics", `{"account_id":"123456789"}`)
	if err != nil {
		t.Fatal(err)
	}
	got := requests()[0]
	for _, want := range []string{
		"q=analytics", "pivot=CAMPAIGN", "timeGranularity=ALL",
		"dateRange=(start:(year:2026,month:11,day:15),end:(year:2026,month:12,day:14))", // last_30d ends yesterday
		"accounts=List(urn%3Ali%3AsponsoredAccount%3A123456789)",
		"fields=impressions,clicks,landingPageClicks,totalEngagements,costInLocalCurrency,costInUsd,externalWebsiteConversions,oneClickLeads,pivotValues",
	} {
		if !strings.Contains(got.query, want) {
			t.Errorf("query missing %q:\n%s", want, got.query)
		}
	}
	if strings.HasSuffix(got.query, "dateRange") || strings.Contains(got.query, ",dateRange") {
		t.Errorf("dateRange requested as a field for ALL granularity: %s", got.query)
	}
	elements := result["elements"].([]any)
	derived := elements[0].(map[string]any)["derived"].(map[string]any)
	for name, want := range map[string]float64{"ctrPercent": 5, "cpm": 25, "cpc": 0.5, "costPerConversion": 5, "engagementRatePercent": 10, "conversionRatePercent": 10} {
		if derived[name] != want {
			t.Errorf("derived[%s] = %v, want %v", name, derived[name], want)
		}
	}
	if _, has := elements[1].(map[string]any)["derived"]; has {
		t.Errorf("derived metrics were computed from zero impressions: %v", elements[1])
	}
}

func TestGetAnalyticsOptions(t *testing.T) {
	agent, requests := newTestAgent(t, analyticsBody)
	_, err := call(t, agent, "get_analytics", `{"account_id":"123456789","pivot":"MEMBER_JOB_FUNCTION","time_granularity":"DAILY","since":"2026-12-01","until":"2026-12-07","campaign_ids":"111111, 222222","campaign_group_ids":"333333","metrics":"impressions,clicks,impressions"}`)
	if err != nil {
		t.Fatal(err)
	}
	q := requests()[0].query
	for _, want := range []string{"pivot=MEMBER_JOB_FUNCTION", "timeGranularity=DAILY", "dateRange=(start:(year:2026,month:12,day:1),end:(year:2026,month:12,day:7))",
		"campaigns=List(urn%3Ali%3AsponsoredCampaign%3A111111,urn%3Ali%3AsponsoredCampaign%3A222222)", "campaignGroups=List(urn%3Ali%3AsponsoredCampaignGroup%3A333333)",
		"fields=impressions,clicks,pivotValues,dateRange"} {
		if !strings.Contains(q, want) {
			t.Errorf("query missing %q:\n%s", want, q)
		}
	}
	// Presets: this_month ends today, last_month is the whole previous month.
	for preset, want := range map[string]string{
		"last_7d":      "dateRange=(start:(year:2026,month:12,day:8),end:(year:2026,month:12,day:14))",
		"this_month":   "dateRange=(start:(year:2026,month:12,day:1),end:(year:2026,month:12,day:15))",
		"last_month":   "dateRange=(start:(year:2026,month:11,day:1),end:(year:2026,month:11,day:30))",
		"year_to_date": "dateRange=(start:(year:2026,month:1,day:1),end:(year:2026,month:12,day:15))",
	} {
		before := len(requests())
		if _, err := call(t, agent, "get_analytics", `{"account_id":"123456789","date_preset":"`+preset+`"}`); err != nil {
			t.Fatal(err)
		}
		if got := requests()[before].query; !strings.Contains(got, want) {
			t.Errorf("%s: %s\nwant %s", preset, got, want)
		}
	}
}

func TestBadInputNeverReachesTheNetwork(t *testing.T) {
	agent, requests := newTestAgent(t, `{}`)
	nineteenMetrics := "aa,ab,ac,ad,ae,af,ag,ah,ai,aj,ak,al,am,an,ao,ap,aq,ar,as"
	cases := []struct{ name, args string }{
		{"get_ad_account", `{"account_id":"abc"}`},
		{"get_ad_account", `{"account_id":"123456789/../x"}`},
		{"get_ad_account", `{"account_id":"123456789","method":"POST"}`},
		{"list_ad_accounts", `{"status":"HACKED"}`},
		{"list_ad_accounts", `{"type":"PERSONAL"}`},
		{"list_ad_accounts", `{"page_size":0}`},
		{"list_ad_accounts", `{"page_size":1001}`},
		{"list_ad_accounts", `{"page_token":"a b"}`},
		{"list_objects", `{"account_id":"123456789","object_type":"audiences"}`},
		{"list_objects", `{"account_id":"123456789","object_type":"campaigns","status":"ACTIVE)),x:(y"}`},
		{"list_objects", `{"account_id":"123456789","object_type":"creatives","page_size":101}`},
		{"list_objects", `{"account_id":"123456789","object_type":"creatives","campaign_group_id":"11111"}`},
		{"list_objects", `{"account_id":"123456789","object_type":"campaigns","campaign_id":"11111"}`},
		{"list_objects", `{"account_id":"123456789","object_type":"campaigns","campaign_group_id":"1a"}`},
		{"get_object", `{"account_id":"123456789","object_type":"campaigns","object_id":"x"}`},
		{"get_object", `{"account_id":"123456789","object_type":"conversions","object_id":"12345"}`},
		{"get_analytics", `{"account_id":"123456789","pivot":"MEMBER_FOO"}`},
		{"get_analytics", `{"account_id":"123456789","time_granularity":"HOURLY"}`},
		{"get_analytics", `{"account_id":"123456789","date_preset":"last_year"}`},
		{"get_analytics", `{"account_id":"123456789","date_preset":"last_7d","since":"2026-12-01"}`},
		{"get_analytics", `{"account_id":"123456789","since":"2026-12-10","until":"2026-12-01"}`},
		{"get_analytics", `{"account_id":"123456789","since":"2027-01-01"}`},
		{"get_analytics", `{"account_id":"123456789","since":"12/01/2026"}`},
		{"get_analytics", `{"account_id":"123456789","until":"2026-12-01"}`},
		{"get_analytics", `{"account_id":"123456789","metrics":"clicks;drop"}`},
		{"get_analytics", `{"account_id":"123456789","metrics":"` + nineteenMetrics + `"}`},
		{"get_analytics", `{"account_id":"123456789","pivot":"MEMBER_INDUSTRY","metrics":"approximateMemberReach"}`},
		{"get_analytics", `{"account_id":"123456789","since":"2026-01-01","metrics":"approximateMemberReach"}`},
		{"get_analytics", `{"account_id":"123456789","campaign_ids":"1,2"}`},
		{"compare_periods", `{"account_id":"123456789","since":"2026-12-01","until":"2026-12-07"}`},
		{"compare_periods", `{"account_id":"123456789","since":"2026-12-01","until":"2026-12-07","compare_since":"2026-11-30","compare_until":"2026-11-24"}`},
		{"create_campaign", `{}`},
		{"update_campaign", `{"id":"1"}`},
	}
	for _, c := range cases {
		if _, err := call(t, agent, c.name, c.args); err == nil {
			t.Errorf("%s %s was accepted", c.name, c.args)
		}
	}
	if n := len(requests()); n != 0 {
		t.Fatalf("%d requests reached the server", n)
	}
}

func TestComparePeriods(t *testing.T) {
	current := `{"elements":[{"pivotValues":["urn:li:sponsoredCampaign:1"],"impressions":2000,"clicks":120},{"pivotValues":["urn:li:sponsoredCampaign:3"],"impressions":10,"clicks":1}]}`
	previous := `{"elements":[{"pivotValues":["urn:li:sponsoredCampaign:1"],"impressions":1000,"clicks":100},{"pivotValues":["urn:li:sponsoredCampaign:2"],"impressions":50,"clicks":0}]}`
	agent, requests := newTestAgent(t, current, previous)
	result, err := call(t, agent, "compare_periods", `{"account_id":"123456789","since":"2026-12-01","until":"2026-12-07","compare_since":"2026-11-24","compare_until":"2026-11-30","metrics":"impressions,clicks"}`)
	if err != nil {
		t.Fatal(err)
	}
	seen := requests()
	if len(seen) != 2 || !strings.Contains(seen[0].query, "start:(year:2026,month:12,day:1)") || !strings.Contains(seen[1].query, "start:(year:2026,month:11,day:24)") {
		t.Fatalf("requests = %+v", seen)
	}
	changes := result["changes"].([]any)
	if len(changes) != 3 {
		t.Fatalf("changes = %v", changes)
	}
	first := changes[0].(map[string]any)["metrics"].(map[string]any)
	clicks := first["clicks"].(map[string]any)
	if clicks["current"] != 120.0 || clicks["previous"] != 100.0 || clicks["change"] != 20.0 || clicks["changePercent"] != 20.0 {
		t.Fatalf("clicks change = %v", clicks)
	}
	if first["impressions"].(map[string]any)["changePercent"] != 100.0 {
		t.Fatalf("impressions change = %v", first["impressions"])
	}
	if ctr := first["ctrPercent"].(map[string]any); ctr["current"] != 6.0 || ctr["previous"] != 10.0 {
		t.Fatalf("derived ctr change = %v", ctr)
	}
	// A campaign only present in one period still appears, without a percentage.
	only := changes[2].(map[string]any)["metrics"].(map[string]any)["clicks"].(map[string]any)
	if _, has := only["changePercent"]; has {
		t.Fatalf("percent computed without a previous value: %v", only)
	}
}

func TestToolDefinitionsAreStrictObjects(t *testing.T) {
	definitions := NewAgent(nil).ToolDefinitions()
	names := map[string]bool{}
	for _, definition := range definitions {
		names[definition.Name] = true
		var schema struct {
			Type                 string `json:"type"`
			AdditionalProperties *bool  `json:"additionalProperties"`
		}
		if err := json.Unmarshal(definition.Parameters, &schema); err != nil || schema.Type != "object" || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Errorf("%s schema is not a strict object: %s (%v)", definition.Name, definition.Parameters, err)
		}
	}
	for _, name := range []string{"list_ad_accounts", "get_ad_account", "list_objects", "get_object", "get_analytics", "compare_periods"} {
		if !names[name] {
			t.Errorf("tool %s missing", name)
		}
	}
	for name := range names {
		if strings.HasPrefix(name, "create") || strings.HasPrefix(name, "update") || strings.HasPrefix(name, "delete") {
			t.Errorf("write tool %s exposed", name)
		}
	}
}

func TestAPIErrorsAreReturnedNotSwallowed(t *testing.T) {
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"Not enough permissions","status":403}`, http.StatusForbidden)
	})
	agent := NewAgent(client)
	_, err := agent.Call(context.Background(), "list_objects", json.RawMessage(`{"account_id":"123456789","object_type":"campaigns"}`))
	if err == nil || !strings.Contains(err.Error(), "Not enough permissions") {
		t.Fatalf("permission error was swallowed: %v", err)
	}
}

var _ = httptest.NewServer
