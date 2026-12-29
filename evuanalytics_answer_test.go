package main

import (
	"strings"
	"testing"

	"evuedit/internal/evuanalytics"
)

func TestAnalyticsAnswersAreSentences(t *testing.T) {
	report := evuanalytics.Report{PropertyID: "123456", StartDate: "7daysAgo", EndDate: "yesterday", Metrics: []string{"activeUsers"}}
	got := analyticsReportAnswer(report, false)
	if !strings.HasPrefix(got, "From 7 days ago to yesterday, Google Analytics recorded no visitors for property 123456.") {
		t.Fatalf("empty = %q", got)
	}
	report.Metrics = []string{"activeUsers", "bounceRate"}
	report.Rows, report.RowCount = []map[string]string{{"activeUsers": "120", "bounceRate": "0.425"}}, 1
	if got := analyticsReportAnswer(report, false); got != "From 7 days ago to yesterday, you had 120 visitors and 42.5% bounce rate." {
		t.Fatalf("totals = %q", got)
	}
	report = evuanalytics.Report{StartDate: "today", EndDate: "today", Metrics: []string{"screenPageViews"}, Dimensions: []string{"pagePath"},
		Rows: []map[string]string{{"pagePath": "/", "screenPageViews": "42"}}, RowCount: 3}
	want := "Today, by page:\n1. /: 42 page views\nThere are 2 more rows in the report data."
	if got := analyticsReportAnswer(report, false); got != want {
		t.Fatalf("rows = %q", got)
	}
	if got := analyticsReportAnswer(evuanalytics.Report{}, true); !strings.HasPrefix(got, "No one has been active") {
		t.Fatalf("realtime = %q", got)
	}
}
