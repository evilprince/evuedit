package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"evuedit/internal/evuanalytics"
)

func TestInferenceAgentGetsAdsReportingOnly(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token") // inference modules are listed only with a token
	all, err := selectPlannerModules("")
	if err != nil {
		t.Fatal(err)
	}
	names := func(agents []string, allowed []plannerModule) map[string]bool {
		tools, _, err := withInferenceReporting(nil, agents, allowed)
		if err != nil {
			t.Fatal(err)
		}
		result := map[string]bool{}
		for _, tool := range tools {
			result[tool.Name] = true
		}
		return result
	}
	got := names([]string{"inference"}, all)
	if len(got) != 6 || !got["run_google_analytics"] || !got["run_google_marketing"] || !got["run_meta_ads"] || !got["run_linkedin_ads"] || !got["run_tiktok_ads"] || !got["run_msads"] {
		t.Fatalf("inference tools = %v", got)
	}
	if got := names([]string{"image"}, all); len(got) != 0 {
		t.Fatalf("image agent gained %v", got)
	}
	only, err := selectPlannerModules("evuinference")
	if err != nil {
		t.Fatal(err)
	}
	if got := names([]string{"inference"}, only); len(got) != 0 {
		t.Fatalf("--module restriction ignored: %v", got)
	}
}

func TestQueryCustomerIDDefault(t *testing.T) {
	t.Setenv("GOOGLE_ADS_CUSTOMER_ID", " 1234567890 ")
	if got := queryCustomerID(""); got != "1234567890" {
		t.Fatalf("default = %q", got)
	}
	if got := queryCustomerID("999-999-9999"); got != "999-999-9999" {
		t.Fatalf("explicit = %q", got)
	}
}

func TestGoogleAdsQueryWithoutUnusedArguments(t *testing.T) {
	tools, err := loadPlannerTools("evumarketing")
	if err != nil {
		t.Fatal(err)
	}
	reply := `{"calls":[{"name":"run_google_marketing","arguments":{"platform":"google","action":"query_ads_metrics","gaql":"SELECT campaign.name FROM campaign WHERE segments.date DURING TODAY"}}]}`
	response, err := parseInferencePlannerResponse(reply, tools)
	if err != nil {
		t.Fatal(err)
	}
	module, _, command, _, err := plannerCommand(response.Output[0])
	if err != nil || module != "evumarketing" || !strings.Contains(command, "--operations ''") {
		t.Fatalf("module=%q command=%s err=%v", module, command, err)
	}
	// A real gap, such as no action, is still rejected.
	if _, err := parseInferencePlannerResponse(`{"calls":[{"name":"run_google_marketing","arguments":{"platform":"google"}}]}`, tools); err == nil {
		t.Fatal("missing action accepted")
	}
}

func TestMetaAccountDefault(t *testing.T) {
	t.Setenv("META_AD_ACCOUNT_ID", " 1234567890 ")
	if got := defaultMetaAccount(""); got != "act_1234567890" {
		t.Fatalf("default = %q", got)
	}
	t.Setenv("META_AD_ACCOUNT_ID", "act_1234567890")
	if got := defaultMetaAccount(""); got != "act_1234567890" {
		t.Fatalf("prefixed default = %q", got)
	}
	if got := defaultMetaAccount("987654321"); got != "987654321" {
		t.Fatalf("explicit = %q", got)
	}
}

func TestMetaAdsQueryWithoutUnusedArguments(t *testing.T) {
	tools, err := loadPlannerTools("evumeta")
	if err != nil {
		t.Fatal(err)
	}
	reply := `{"calls":[{"name":"run_meta_ads","arguments":{"action":"get_insights","date_preset":"today"}}]}`
	response, err := parseInferencePlannerResponse(reply, tools)
	if err != nil {
		t.Fatal(err)
	}
	module, _, command, _, err := plannerCommand(response.Output[0])
	if err != nil || module != "evumeta" || !strings.Contains(command, "--date-preset") {
		t.Fatalf("module=%q command=%s err=%v", module, command, err)
	}
	if _, err := parseInferencePlannerResponse(`{"calls":[{"name":"run_meta_ads","arguments":{}}]}`, tools); err == nil {
		t.Fatal("missing action accepted")
	}
}

func TestLinkedInAccountDefault(t *testing.T) {
	t.Setenv("LINKEDIN_AD_ACCOUNT_ID", " 512345678 ")
	if got := defaultLinkedInAccount(""); got != "512345678" {
		t.Fatalf("default = %q", got)
	}
	if got := defaultLinkedInAccount("999"); got != "999" {
		t.Fatalf("explicit = %q", got)
	}
}

func TestLinkedInAdsQueryWithoutUnusedArguments(t *testing.T) {
	tools, err := loadPlannerTools("evulinkedin")
	if err != nil {
		t.Fatal(err)
	}
	reply := `{"calls":[{"name":"run_linkedin_ads","arguments":{"action":"get_analytics","date_preset":"last_7d"}}]}`
	response, err := parseInferencePlannerResponse(reply, tools)
	if err != nil {
		t.Fatal(err)
	}
	module, _, command, _, err := plannerCommand(response.Output[0])
	if err != nil || module != "evulinkedin" || !strings.Contains(command, "--date-preset") {
		t.Fatalf("module=%q command=%s err=%v", module, command, err)
	}
	if _, err := parseInferencePlannerResponse(`{"calls":[{"name":"run_linkedin_ads","arguments":{}}]}`, tools); err == nil {
		t.Fatal("missing action accepted")
	}
}

func TestTikTokAdvertiserDefault(t *testing.T) {
	t.Setenv("TIKTOK_ADVERTISER_IDS", " 7000000000001 , 7000000000002")
	if got := defaultTikTokAdvertiser(""); got != "7000000000001" {
		t.Fatalf("default = %q", got)
	}
	if got := defaultTikTokAdvertiser("999"); got != "999" {
		t.Fatalf("explicit = %q", got)
	}
}

func TestTikTokAdsQueryWithoutUnusedArguments(t *testing.T) {
	tools, err := loadPlannerTools("evutiktok")
	if err != nil {
		t.Fatal(err)
	}
	reply := `{"calls":[{"name":"run_tiktok_ads","arguments":{"action":"get_insights","date_preset":"last_7d"}}]}`
	response, err := parseInferencePlannerResponse(reply, tools)
	if err != nil {
		t.Fatal(err)
	}
	module, _, command, _, err := plannerCommand(response.Output[0])
	if err != nil || module != "evutiktok" || !strings.Contains(command, "--date-preset") {
		t.Fatalf("module=%q command=%s err=%v", module, command, err)
	}
	if _, err := parseInferencePlannerResponse(`{"calls":[{"name":"run_tiktok_ads","arguments":{}}]}`, tools); err == nil {
		t.Fatal("missing action accepted")
	}
}

func TestMsadsAccountDefault(t *testing.T) {
	t.Setenv("MSADS_ACCOUNT_IDS", " 111111 , 222222")
	if got := defaultMsadsAccount(""); got != "111111" {
		t.Fatalf("default = %q", got)
	}
	if got := defaultMsadsAccount("999"); got != "999" {
		t.Fatalf("explicit = %q", got)
	}
}

func TestMsadsQueryWithoutUnusedArguments(t *testing.T) {
	tools, err := loadPlannerTools("evumsads")
	if err != nil {
		t.Fatal(err)
	}
	reply := `{"calls":[{"name":"run_msads","arguments":{"action":"get_report","date_preset":"last_7d"}}]}`
	response, err := parseInferencePlannerResponse(reply, tools)
	if err != nil {
		t.Fatal(err)
	}
	module, _, command, _, err := plannerCommand(response.Output[0])
	if err != nil || module != "evumsads" || !strings.Contains(command, "--date-preset") {
		t.Fatalf("module=%q command=%s err=%v", module, command, err)
	}
	if _, err := parseInferencePlannerResponse(`{"calls":[{"name":"run_msads","arguments":{}}]}`, tools); err == nil {
		t.Fatal("missing action accepted")
	}
}

func TestAnalyticsQueryThroughPlannerAndModule(t *testing.T) {
	tools, err := loadPlannerTools("evuanalytics")
	if err != nil {
		t.Fatal(err)
	}
	reply := `{"calls":[{"name":"run_google_analytics","arguments":{"action":"run_report","start_date":"7daysAgo"}}]}`
	response, err := parseInferencePlannerResponse(reply, tools)
	if err != nil {
		t.Fatal(err)
	}
	module, args, _, _, err := plannerCommand(response.Output[0])
	if err != nil || module != "evuanalytics" {
		t.Fatalf("module=%q args=%v err=%v", module, args, err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/data/properties/123456:runReport" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"metricHeaders":[{"name":"activeUsers"}],"rows":[{"metricValues":[{"value":"7"}]}]}`))
	}))
	defer server.Close()
	original := newAnalyticsClient
	newAnalyticsClient = func(context.Context) (*evuanalytics.Client, error) {
		return evuanalytics.NewClientWithHTTPClient(server.Client(), server.URL+"/data", server.URL+"/admin"), nil
	}
	defer func() { newAnalyticsClient = original }()
	t.Setenv("GOOGLE_ANALYTICS_PROPERTY_ID", "123456")
	var out bytes.Buffer
	if err := (analyticsTool{}).Run(args[2:], &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"activeUsers": "7"`) {
		t.Fatalf("output = %s", out.String())
	}
}
