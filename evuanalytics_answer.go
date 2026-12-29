package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"evuedit/internal/evuanalytics"
)

// maxAnswerItems keeps the answer short; the full rows stay in the result data.
const maxAnswerItems = 10

var analyticsLabels = map[string]string{
	"activeUsers": "visitors", "totalUsers": "total users", "newUsers": "new visitors",
	"sessions": "sessions", "screenPageViews": "page views", "eventCount": "events",
	"keyEvents": "key events", "totalRevenue": "total revenue", "bounceRate": "bounce rate",
	"engagementRate": "engagement rate", "averageSessionDuration": "average session length",
	"pagePath": "page", "pageTitle": "page title", "country": "country", "city": "city",
	"deviceCategory": "device", "date": "date", "sessionSource": "traffic source",
	"sessionDefaultChannelGroup": "channel", "eventName": "event", "unifiedScreenName": "screen",
}

// analyticsLabel turns a GA4 API name into words.
func analyticsLabel(name string) string {
	if label := analyticsLabels[name]; label != "" {
		return label
	}
	var words strings.Builder
	for _, r := range name {
		if unicode.IsUpper(r) {
			words.WriteByte(' ')
			r = unicode.ToLower(r)
		}
		words.WriteRune(r)
	}
	return strings.TrimSpace(words.String())
}

func analyticsValue(metric, value string) string {
	number, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return value
	}
	switch {
	case strings.HasSuffix(metric, "Rate"):
		return fmt.Sprintf("%.1f%%", number*100)
	case strings.HasSuffix(metric, "Duration"):
		seconds := int(number + 0.5)
		if seconds < 60 {
			return fmt.Sprintf("%d sec", seconds)
		}
		return fmt.Sprintf("%d min %d sec", seconds/60, seconds%60)
	}
	return value
}

func analyticsDate(value string) string {
	if days, found := strings.CutSuffix(value, "daysAgo"); found {
		return days + " days ago"
	}
	return value
}

func analyticsPeriod(report evuanalytics.Report) string {
	start, end := report.StartDate, report.EndDate
	switch {
	case start == end:
		return analyticsDate(start)
	default:
		return fmt.Sprintf("from %s to %s", analyticsDate(start), analyticsDate(end))
	}
}

func joinWords(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func rowMetrics(report evuanalytics.Report, row map[string]string) string {
	var parts []string
	for _, metric := range report.Metrics {
		parts = append(parts, analyticsValue(metric, row[metric])+" "+analyticsLabel(metric))
	}
	return joinWords(parts)
}

// analyticsReportAnswer describes a report in plain sentences.
func analyticsReportAnswer(report evuanalytics.Report, realtime bool) string {
	when := "In the last 30 minutes"
	if !realtime {
		when = analyticsPeriod(report)
		when = strings.ToUpper(when[:1]) + when[1:]
	}
	if len(report.Rows) == 0 {
		if realtime {
			return "No one has been active on your site or app in the last 30 minutes."
		}
		var names []string
		for _, metric := range report.Metrics {
			names = append(names, analyticsLabel(metric))
		}
		return fmt.Sprintf("%s, Google Analytics recorded no %s for property %s. If you expected data, check that this is the right property and that tracking is installed on your site or app.", when, joinWords(names), report.PropertyID)
	}
	if len(report.Dimensions) == 0 {
		return fmt.Sprintf("%s, you had %s.", when, rowMetrics(report, report.Rows[0]))
	}
	var by []string
	for _, dimension := range report.Dimensions {
		by = append(by, analyticsLabel(dimension))
	}
	lines := []string{fmt.Sprintf("%s, by %s:", when, joinWords(by))}
	for i, row := range report.Rows {
		if i == maxAnswerItems {
			break
		}
		var keys []string
		for _, dimension := range report.Dimensions {
			keys = append(keys, row[dimension])
		}
		lines = append(lines, fmt.Sprintf("%d. %s: %s", i+1, strings.Join(keys, ", "), rowMetrics(report, row)))
	}
	if more := report.RowCount - min(len(report.Rows), maxAnswerItems); more > 0 {
		lines = append(lines, fmt.Sprintf("There are %d more rows in the report data.", more))
	}
	return strings.Join(lines, "\n")
}

func analyticsPropertiesAnswer(properties []evuanalytics.Property) string {
	if len(properties) == 0 {
		return "This Google account has no Google Analytics properties."
	}
	lines := []string{"You can see these Google Analytics properties:"}
	for i, property := range properties {
		if i == maxAnswerItems {
			lines = append(lines, fmt.Sprintf("There are %d more in the result data.", len(properties)-i))
			break
		}
		lines = append(lines, fmt.Sprintf("%d. %s (ID %s, account %s)", i+1, property.Name, property.ID, property.Account))
	}
	return strings.Join(lines, "\n")
}
