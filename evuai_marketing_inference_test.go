package main

import (
	"strings"
	"testing"
)

func TestInferenceAgentGetsGoogleAdsReportingOnly(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token") // inference modules are listed only with a token
	all, err := selectPlannerModules("")
	if err != nil {
		t.Fatal(err)
	}
	names := func(agents []string, allowed []plannerModule) map[string]bool {
		tools, _, err := withInferenceGoogleAdsReporting(nil, agents, allowed)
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
	if len(got) != 1 || !got["run_google_marketing"] {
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
