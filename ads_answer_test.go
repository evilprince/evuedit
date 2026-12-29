package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func decoded(t *testing.T, text string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestAdsAnswersAreSentences(t *testing.T) {
	cases := []struct{ got, want string }{
		{googleAdsAnswer(decoded(t, `[{"results":[{"campaign":{"name":"Sale","resourceName":"customers/1/campaigns/2"},"metrics":{"impressions":"100","clicks":"5","costMicros":"2500000"}}]}]`)),
			"Google Ads:\nSale: impressions 100, clicks 5, spend 2.50"},
		{googleAdsAnswer(decoded(t, `{"resourceNames":["customers/7363586684"]}`)), "Google Ads:\nID 7363586684"},
		{metaAnswer("get_ad_account", decoded(t, `{"name":"Main","account_status":1,"currency":"INR","amount_spent":"12345","id":"act_1"}`), ""),
			"Meta Ads:\nMain: status active, total spend 123.45 INR, ID act_1"},
		{linkedinAnswer("get_analytics", decoded(t, `{"elements":[{"pivotValues":["urn:li:sponsoredCampaign:9"],"impressions":10,"costInLocalCurrency":"3.5"}]}`), "in the last 7 days"),
			"LinkedIn Ads in the last 7 days:\nurn:li:sponsoredCampaign:9: impressions 10, spend 3.50"},
		{tiktokAnswer("get_insights", decoded(t, `{"data":{"list":[{"dimensions":{"campaign_id":"77"},"metrics":{"spend":"4","clicks":"2"}}]}}`), "today"),
			"TikTok Ads today:\nID 77: clicks 2, spend 4.00"},
		{msadsAnswer("compare_periods", decoded(t, `{"changes":[{"key":"Brand","metrics":{"Clicks":{"current":8,"previous":5}}}]}`), ""),
			"Microsoft Ads:\nBrand: clicks 8 (before: 5)"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	if got := metaAnswer("get_insights", decoded(t, `{"data":[]}`), "today"); !strings.HasPrefix(got, "Meta Ads today: no results found.") {
		t.Errorf("empty = %q", got)
	}
}
