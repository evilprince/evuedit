package evuanalytics

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	propertyPattern = regexp.MustCompile(`^(properties/)?([0-9]{4,20})$`)
	fieldPattern    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(:[A-Za-z0-9_ .-]+)?$`)
	datePattern     = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2}|today|yesterday|[0-9]{1,4}daysAgo)$`)
)

// Request holds the arguments of every action. Unused fields are ignored.
type Request struct {
	PropertyID string
	Metrics    string // comma-separated API names
	Dimensions string // comma-separated API names
	StartDate  string
	EndDate    string
	OrderBy    string // a requested metric or dimension; "-" first means descending
	Limit      int
	Offset     int
}

// Report is a flattened GA4 report: one map per row, keyed by field name.
type Report struct {
	PropertyID string              `json:"propertyId"`
	StartDate  string              `json:"startDate,omitempty"`
	EndDate    string              `json:"endDate,omitempty"`
	Metrics    []string            `json:"metrics"`
	Dimensions []string            `json:"dimensions"`
	Rows       []map[string]string `json:"rows"`
	RowCount   int                 `json:"rowCount"`
}

// Property is one GA4 property the signed-in user can read.
type Property struct {
	ID      string `json:"propertyId"`
	Name    string `json:"name"`
	Account string `json:"account"`
}

// Field is a metric or dimension a property supports.
type Field struct {
	Name  string `json:"apiName"`
	Label string `json:"uiName"`
}

// Fields lists what reports on a property may ask for.
type Fields struct {
	Metrics    []Field `json:"metrics"`
	Dimensions []Field `json:"dimensions"`
}

func normalizeProperty(value string) (string, error) {
	match := propertyPattern.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return "", errors.New("a numeric Google Analytics property ID is required (--property-id or GOOGLE_ANALYTICS_PROPERTY_ID); list_properties shows yours")
	}
	return "properties/" + match[2], nil
}

func splitFields(value, fallback, kind string, max int) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		value = fallback
	}
	var names []string
	for _, name := range strings.Split(value, ",") {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if !fieldPattern.MatchString(name) {
			return nil, fmt.Errorf("%q is not a valid %s name", name, kind)
		}
		names = append(names, name)
	}
	if len(names) > max {
		return nil, fmt.Errorf("at most %d %ss are allowed", max, kind)
	}
	return names, nil
}

func named(names []string) []map[string]string {
	result := make([]map[string]string, 0, len(names))
	for _, name := range names {
		result = append(result, map[string]string{"name": name})
	}
	return result
}

type reportResponse struct {
	DimensionHeaders []struct{ Name string } `json:"dimensionHeaders"`
	MetricHeaders    []struct{ Name string } `json:"metricHeaders"`
	Rows             []struct {
		DimensionValues []struct{ Value string } `json:"dimensionValues"`
		MetricValues    []struct{ Value string } `json:"metricValues"`
	} `json:"rows"`
	RowCount int `json:"rowCount"`
}

func (r reportResponse) flatten() Report {
	report := Report{Rows: []map[string]string{}, RowCount: r.RowCount}
	for _, row := range r.Rows {
		flat := map[string]string{}
		for i, value := range row.DimensionValues {
			if i < len(r.DimensionHeaders) {
				flat[r.DimensionHeaders[i].Name] = value.Value
			}
		}
		for i, value := range row.MetricValues {
			if i < len(r.MetricHeaders) {
				flat[r.MetricHeaders[i].Name] = value.Value
			}
		}
		report.Rows = append(report.Rows, flat)
	}
	if report.RowCount < len(report.Rows) {
		report.RowCount = len(report.Rows)
	}
	return report
}

func reportBody(request Request, defaultMetrics string) (map[string]any, []string, []string, error) {
	metrics, err := splitFields(request.Metrics, defaultMetrics, "metric", 10)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(metrics) == 0 {
		return nil, nil, nil, errors.New("at least one metric is required")
	}
	dimensions, err := splitFields(request.Dimensions, "", "dimension", 9)
	if err != nil {
		return nil, nil, nil, err
	}
	if request.Limit < 0 || request.Limit > 10000 || request.Offset < 0 {
		return nil, nil, nil, errors.New("limit must be between 1 and 10000 and offset must not be negative")
	}
	limit := request.Limit
	if limit == 0 {
		limit = 100
	}
	body := map[string]any{"metrics": named(metrics), "dimensions": named(dimensions), "limit": strconv.Itoa(limit)}
	if order := strings.TrimSpace(request.OrderBy); order != "" {
		name := strings.TrimPrefix(order, "-")
		rule := map[string]any{"desc": strings.HasPrefix(order, "-")}
		switch {
		case contains(metrics, name):
			rule["metric"] = map[string]string{"metricName": name}
		case contains(dimensions, name):
			rule["dimension"] = map[string]string{"dimensionName": name}
		default:
			return nil, nil, nil, fmt.Errorf("order_by %q must be one of the requested metrics or dimensions", name)
		}
		body["orderBys"] = []any{rule}
	}
	return body, metrics, dimensions, nil
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// RunReport runs a standard report. Dates default to the last 28 full days.
func (c *Client) RunReport(ctx context.Context, request Request) (Report, error) {
	property, err := normalizeProperty(request.PropertyID)
	if err != nil {
		return Report{}, err
	}
	body, metrics, dimensions, err := reportBody(request, "activeUsers,sessions,screenPageViews")
	if err != nil {
		return Report{}, err
	}
	start, end := strings.TrimSpace(request.StartDate), strings.TrimSpace(request.EndDate)
	if start == "" {
		start = "28daysAgo"
		if end == "today" {
			start = "today"
		}
	}
	if end == "" {
		end = "yesterday"
		if start == "today" {
			end = "today"
		}
	}
	if !datePattern.MatchString(start) || !datePattern.MatchString(end) {
		return Report{}, errors.New("dates must be YYYY-MM-DD, today, yesterday, or NdaysAgo")
	}
	body["dateRanges"] = []any{map[string]string{"startDate": start, "endDate": end}}
	if request.Offset > 0 {
		body["offset"] = strconv.Itoa(request.Offset)
	}
	var response reportResponse
	if err := c.do(ctx, http.MethodPost, c.dataURL+"/"+property+":runReport", body, &response); err != nil {
		return Report{}, err
	}
	report := response.flatten()
	report.PropertyID, report.StartDate, report.EndDate = strings.TrimPrefix(property, "properties/"), start, end
	report.Metrics, report.Dimensions = metrics, dimensions
	return report, nil
}

// RunRealtimeReport reports on roughly the last 30 minutes.
func (c *Client) RunRealtimeReport(ctx context.Context, request Request) (Report, error) {
	property, err := normalizeProperty(request.PropertyID)
	if err != nil {
		return Report{}, err
	}
	body, metrics, dimensions, err := reportBody(request, "activeUsers")
	if err != nil {
		return Report{}, err
	}
	var response reportResponse
	if err := c.do(ctx, http.MethodPost, c.dataURL+"/"+property+":runRealtimeReport", body, &response); err != nil {
		return Report{}, err
	}
	report := response.flatten()
	report.PropertyID = strings.TrimPrefix(property, "properties/")
	report.Metrics, report.Dimensions = metrics, dimensions
	return report, nil
}

// ListProperties returns every property the signed-in user can read.
func (c *Client) ListProperties(ctx context.Context) ([]Property, error) {
	properties := []Property{}
	token := ""
	for page := 0; page < 20; page++ {
		query := url.Values{"pageSize": {"200"}}
		if token != "" {
			query.Set("pageToken", token)
		}
		var response struct {
			AccountSummaries []struct {
				DisplayName       string `json:"displayName"`
				PropertySummaries []struct {
					Property    string `json:"property"`
					DisplayName string `json:"displayName"`
				} `json:"propertySummaries"`
			} `json:"accountSummaries"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := c.do(ctx, http.MethodGet, c.adminURL+"/accountSummaries?"+query.Encode(), nil, &response); err != nil {
			return nil, err
		}
		for _, account := range response.AccountSummaries {
			for _, property := range account.PropertySummaries {
				properties = append(properties, Property{ID: strings.TrimPrefix(property.Property, "properties/"), Name: property.DisplayName, Account: account.DisplayName})
			}
		}
		if token = response.NextPageToken; token == "" {
			break
		}
	}
	return properties, nil
}

// ListFields returns the metrics and dimensions available on a property.
func (c *Client) ListFields(ctx context.Context, propertyID string) (Fields, error) {
	property, err := normalizeProperty(propertyID)
	if err != nil {
		return Fields{}, err
	}
	var fields Fields
	err = c.do(ctx, http.MethodGet, c.dataURL+"/"+property+"/metadata", nil, &fields)
	return fields, err
}
