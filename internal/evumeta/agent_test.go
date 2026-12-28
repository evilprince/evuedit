package evumeta

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type recorded struct {
	path   string
	method string
	query  url.Values
}

func recordingAgent(t *testing.T) (*Agent, func() []recorded) {
	t.Helper()
	var mu sync.Mutex
	var requests []recorded
	_, client := newMock(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, recorded{path: r.URL.Path, method: r.Method, query: r.URL.Query()})
		mu.Unlock()
		_, _ = w.Write([]byte(`{"data":[]}`))
	})
	return NewAgent(client), func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]recorded(nil), requests...)
	}
}

func TestAgentBuildsExpectedGraphRequests(t *testing.T) {
	agent, requests := recordingAgent(t)
	call := func(name, args string) {
		t.Helper()
		if _, err := agent.Call(context.Background(), name, json.RawMessage(args)); err != nil {
			t.Fatalf("%s %s: %v", name, args, err)
		}
	}
	call("list_ad_accounts", `{"limit":10}`)
	call("get_ad_account", `{"account_id":"123456789"}`)
	call("list_objects", `{"parent_id":"act_123456789","object_type":"campaigns","effective_status":"active, paused","limit":50,"after":"abc="}`)
	call("get_object", `{"object_id":"987654321","fields":"name,creative{id,name}"}`)
	call("get_insights", `{"object_id":"act_123456789","level":"campaign","since":"2026-11-01","until":"2026-11-30","breakdowns":"age,gender","time_increment":"7"}`)
	call("get_insights", `{"object_id":"987654321","date_preset":"last_7d"}`)
	call("get_activities", `{"object_id":"act_123456789","since":"2026-11-01"}`)

	got := requests()
	if len(got) != 7 {
		t.Fatalf("requests = %d, want 7", len(got))
	}
	for _, r := range got {
		if r.method != http.MethodGet {
			t.Fatalf("non-GET request: %s %s", r.method, r.path)
		}
	}
	if got[0].path != "/v26.0/me/adaccounts" || got[0].query.Get("limit") != "10" {
		t.Errorf("list_ad_accounts: %+v", got[0])
	}
	if got[1].path != "/v26.0/act_123456789" || !strings.Contains(got[1].query.Get("fields"), "account_status") {
		t.Errorf("get_ad_account did not normalize the id or use default fields: %+v", got[1])
	}
	if got[2].path != "/v26.0/act_123456789/campaigns" || got[2].query.Get("effective_status") != `["ACTIVE","PAUSED"]` || got[2].query.Get("after") != "abc=" {
		t.Errorf("list_objects: %+v", got[2])
	}
	if got[3].query.Get("fields") != "name,creative{id,name}" {
		t.Errorf("get_object fields: %+v", got[3])
	}
	if got[4].path != "/v26.0/act_123456789/insights" || got[4].query.Get("level") != "campaign" ||
		got[4].query.Get("time_range") != `{"since":"2026-11-01","until":"2026-11-30"}` || got[4].query.Get("breakdowns") != "age,gender" ||
		!strings.Contains(got[4].query.Get("fields"), "campaign_name") || got[4].query.Get("date_preset") != "" {
		t.Errorf("get_insights with dates: %+v", got[4])
	}
	if got[5].query.Get("date_preset") != "last_7d" {
		t.Errorf("get_insights preset: %+v", got[5])
	}
	if got[6].path != "/v26.0/act_123456789/activities" || got[6].query.Get("since") != "2026-11-01" {
		t.Errorf("get_activities: %+v", got[6])
	}
	// Insights default to the last 30 days.
	call("get_insights", `{"object_id":"act_123456789"}`)
	if last := requests()[7]; last.query.Get("date_preset") != "last_30d" || !strings.Contains(last.query.Get("fields"), "account_name") {
		t.Errorf("insights defaults: %+v", last)
	}
}

func TestAgentRejectsBadInputWithoutRequests(t *testing.T) {
	agent, requests := recordingAgent(t)
	cases := map[string]string{
		"get_ad_account":   `{"account_id":"abc"}`,
		"list_objects":     `{"parent_id":"12345","object_type":"campaigns"}`,
		"get_object":       `{"object_id":"12345/../me"}`,
		"get_insights":     `{"object_id":"12345","date_preset":"last_7d","since":"2026-01-01","until":"2026-01-02"}`,
		"get_activities":   `{"object_id":"act_12345","since":"2026-13-45"}`,
		"list_ad_accounts": `{"limit":501}`,
		"unknown_tool":     `{}`,
	}
	more := []struct{ name, args string }{
		{"list_objects", `{"parent_id":"act_12345","object_type":"users"}`},
		{"list_objects", `{"parent_id":"act_12345","object_type":"ads","effective_status":"DROP TABLE"}`},
		{"get_object", `{"object_id":"12345","fields":"name;drop"}`},
		{"get_object", `{"object_id":"12345","fields":"creative{id"}`},
		{"get_insights", `{"object_id":"12345","since":"2026-01-01"}`},
		{"get_insights", `{"object_id":"12345","since":"2026-02-01","until":"2026-01-01"}`},
		{"get_insights", `{"object_id":"12345","date_preset":"forever"}`},
		{"get_insights", `{"object_id":"12345","level":"galaxy"}`},
		{"get_insights", `{"object_id":"12345","time_increment":"91"}`},
		{"get_insights", `{"object_id":"12345","breakdowns":"age;x"}`},
		{"list_ad_accounts", `{"after":"bad cursor!"}`},
		{"list_ad_accounts", `{"access_token":"x"}`},
		{"list_ad_accounts", `{"limit":0}`},
	}
	for name, args := range cases {
		if _, err := agent.Call(context.Background(), name, json.RawMessage(args)); err == nil {
			t.Errorf("%s %s accepted", name, args)
		}
	}
	for _, c := range more {
		if _, err := agent.Call(context.Background(), c.name, json.RawMessage(c.args)); err == nil {
			t.Errorf("%s %s accepted", c.name, c.args)
		}
	}
	if n := len(requests()); n != 0 {
		t.Fatalf("%d requests were sent for invalid input", n)
	}
}

func TestToolDefinitionsAreStrictObjects(t *testing.T) {
	for _, tool := range NewAgent(nil).ToolDefinitions() {
		var schema struct {
			Type                 string `json:"type"`
			AdditionalProperties *bool  `json:"additionalProperties"`
		}
		if err := json.Unmarshal(tool.Parameters, &schema); err != nil || schema.Type != "object" || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Errorf("%s schema is not a strict object: %s", tool.Name, tool.Parameters)
		}
	}
}

func TestAccountStatusFieldName(t *testing.T) {
	agent, requests := recordingAgent(t)
	if _, err := agent.Call(context.Background(), "get_ad_account", json.RawMessage(`{"account_id":"123456789","fields":"status,currency,amount_spent"}`)); err != nil {
		t.Fatal(err)
	}
	if got := requests()[0].query.Get("fields"); got != "account_status,currency,amount_spent" {
		t.Fatalf("fields = %q", got)
	}
}
