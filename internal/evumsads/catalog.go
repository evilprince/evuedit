package evumsads

import (
	"fmt"
	"strings"
)

// Column describes one report column the agent accepts.
type Column struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // attribute or statistic
}

// ReportType describes one supported report.
type ReportType struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Defaults    []string `json:"defaultColumns"`
	Columns     []Column `json:"columns"`

	requestType string
	keyColumns  []string
	allowed     map[string]Column
}

// The column names below are taken from Microsoft's CampaignPerformanceReportColumn,
// AdGroupPerformanceReportColumn and KeywordPerformanceReportColumn documentation.
// This is a curated subset: deprecated columns (AveragePosition) and columns that
// cannot be combined freely (BidMatchType, DeviceOS, TopVsOther, Goal, DeliveredMatchType)
// are left out so every combination here is valid.
var statNames = []string{
	"Impressions", "Clicks", "Ctr", "AverageCpc", "Spend", "AverageCpm", "Conversions", "ConversionRate",
	"CostPerConversion", "Revenue", "ReturnOnAdSpend", "AllConversions", "AllRevenue", "Assists",
}

var shareNames = []string{"ImpressionSharePercent", "ImpressionLostToBudgetPercent", "ImpressionLostToRankAggPercent"}

var qualifiedNames = []string{"ConversionsQualified", "AllConversionsQualified"}

func columns(kind string, names ...string) []Column {
	result := make([]Column, len(names))
	for i, name := range names {
		result[i] = Column{Name: name, Kind: kind}
	}
	return result
}

func buildReport(name, description, requestType string, defaults, keys []string, attributes, stats []string) ReportType {
	report := ReportType{Name: name, Description: description, Defaults: defaults, requestType: requestType, keyColumns: keys, allowed: map[string]Column{}}
	report.Columns = append(columns("attribute", attributes...), columns("statistic", stats...)...)
	for _, column := range report.Columns {
		report.allowed[column.Name] = column
	}
	return report
}

var reportTypes = map[string]ReportType{
	"campaign": buildReport("campaign", "Performance by campaign", "CampaignPerformanceReportRequest",
		[]string{"CampaignId", "CampaignName", "CampaignStatus", "Impressions", "Clicks", "Ctr", "AverageCpc", "Spend", "Conversions"},
		[]string{"CampaignId"},
		[]string{"AccountId", "AccountName", "CampaignId", "CampaignName", "CampaignStatus", "CampaignType", "DeviceType", "Network", "TimePeriod"},
		append(append([]string{}, statNames...), shareNames...)),
	"adgroup": buildReport("adgroup", "Performance by ad group", "AdGroupPerformanceReportRequest",
		[]string{"CampaignId", "CampaignName", "AdGroupId", "AdGroupName", "Status", "Impressions", "Clicks", "Ctr", "AverageCpc", "Spend", "Conversions"},
		[]string{"AdGroupId"},
		[]string{"AccountId", "AccountName", "CampaignId", "CampaignName", "CampaignStatus", "AdGroupId", "AdGroupName", "Status", "CurrencyCode", "Language", "DeviceType", "Network", "TimePeriod"},
		append(append(append([]string{}, statNames...), shareNames...), qualifiedNames...)),
	"keyword": buildReport("keyword", "Performance by keyword", "KeywordPerformanceReportRequest",
		[]string{"CampaignName", "AdGroupId", "AdGroupName", "KeywordId", "Keyword", "Impressions", "Clicks", "Ctr", "AverageCpc", "Spend", "Conversions"},
		[]string{"AdGroupId", "KeywordId"},
		[]string{"AccountId", "AccountName", "CampaignId", "CampaignName", "CampaignStatus", "AdGroupId", "AdGroupName", "AdGroupStatus", "Keyword", "KeywordId", "KeywordStatus", "CurrencyCode", "Language", "DeviceType", "Network", "QualityScore", "CurrentMaxCpc", "TimePeriod"},
		append(append([]string{}, statNames...), qualifiedNames...)),
}

func reportTypeNames() []string { return []string{"campaign", "adgroup", "keyword"} }

func reportCatalog() []ReportType {
	result := make([]ReportType, 0, 3)
	for _, name := range reportTypeNames() {
		result = append(result, reportTypes[name])
	}
	return result
}

// statColumns is every column that is a number worth comparing between periods.
var statColumns = func() map[string]bool {
	result := map[string]bool{}
	for _, report := range reportTypes {
		for _, column := range report.Columns {
			if column.Kind == "statistic" {
				result[column.Name] = true
			}
		}
	}
	return result
}()

var aggregations = map[string]string{"summary": "Summary", "daily": "Daily", "weekly": "Weekly", "monthly": "Monthly"}

const (
	maxDateRangeDays = 365
	maxColumns       = 40
)

// RulesSummary lists the report rules the agent enforces, for list_report_options.
var RulesSummary = []string{
	"Columns must come from list_report_options; each report needs at least one attribute column and one statistic column.",
	"Daily, weekly and monthly reports add the TimePeriod column automatically; summary reports have none.",
	"Date ranges are custom ranges of at most 365 days that do not end in the future; dates are in the account's report time zone (Pacific time by default).",
	"At most 40 columns and 300 campaign IDs per request; at most 5000 rows are returned.",
	"Reports are built by Microsoft and can take up to a few minutes; the request gives up after 5 minutes and returns the report request ID.",
	"Numbers are requested with FormatVersion 2.0 (no thousands separators).",
}

func (r ReportType) resolveColumns(value, aggregation string) ([]string, error) {
	names := r.Defaults
	if strings.TrimSpace(value) != "" {
		names = nil
		for _, item := range strings.Split(value, ",") {
			names = append(names, strings.TrimSpace(item))
		}
	}
	var result []string
	seen := map[string]bool{}
	attributes, stats := 0, 0
	for _, name := range names {
		column, ok := r.allowed[name]
		if !ok {
			return nil, fmt.Errorf("column %q is not supported for %s reports; call list_report_options", name, r.Name)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		result = append(result, name)
		if column.Kind == "attribute" && name != "TimePeriod" {
			attributes++
		}
		if column.Kind == "statistic" && !strings.HasPrefix(name, "Impression") {
			stats++
		}
	}
	if attributes == 0 || stats == 0 {
		return nil, fmt.Errorf("a %s report needs at least one attribute column (such as %s) and one statistic column (such as Clicks)", r.Name, r.keyColumns[0])
	}
	if aggregation != "summary" && !seen["TimePeriod"] {
		result = append([]string{"TimePeriod"}, result...)
	}
	if aggregation == "summary" && seen["TimePeriod"] {
		return nil, fmt.Errorf("TimePeriod needs aggregation daily, weekly, or monthly")
	}
	if len(result) > maxColumns {
		return nil, fmt.Errorf("request at most %d columns", maxColumns)
	}
	return result, nil
}

// withColumns returns columns with the required ones added at the front when missing.
func withColumns(required, columns []string) []string {
	have := map[string]bool{}
	for _, name := range columns {
		have[name] = true
	}
	var result []string
	for _, name := range required {
		if !have[name] {
			result = append(result, name)
		}
	}
	return append(result, columns...)
}
