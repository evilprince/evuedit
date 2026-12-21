package evumsads

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PlatformMicrosoft identifies the platform this agent covers.
const PlatformMicrosoft = "microsoft"

const maxRowsReturned = 5000

// Agent is the read-only Microsoft Advertising tool set for the evumsads agent.
// It reads accounts, campaigns, ad groups, ads and performance reports only.
type Agent struct {
	client *Client
	now    func() time.Time
}

func NewAgent(client *Client) *Agent { return &Agent{client: client, now: time.Now} }

func (a *Agent) Name() string     { return "evumsads" }
func (a *Agent) Platform() string { return PlatformMicrosoft }

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolDefinitions returns the read-only tool registry exposed to an LLM loop.
func (a *Agent) ToolDefinitions() []ToolDefinition {
	types := enumJSON(reportTypeNames())
	presets := enumJSON(datePresets)
	return []ToolDefinition{
		{Name: "list_accounts", Description: "List the Microsoft Advertising accounts the signed-in user can access.", Parameters: json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)},
		{Name: "list_objects", Description: "List campaigns, ad groups, or ads of an account.", Parameters: json.RawMessage(`{"type":"object","properties":{"account_id":{"type":"string"},"object_type":{"type":"string","enum":["campaigns","adgroups","ads"]},"campaign_id":{"type":"string","description":"Required for adgroups"},"adgroup_id":{"type":"string","description":"Required for ads"},"campaign_type":{"type":"string","description":"Campaigns: space-separated types, default Search"}},"required":["account_id","object_type"],"additionalProperties":false}`)},
		{Name: "get_report", Description: "Run a performance report (campaign, ad group, or keyword) and return its rows. Takes up to a few minutes.", Parameters: json.RawMessage(`{"type":"object","properties":{"account_id":{"type":"string"},"report_type":{"type":"string","enum":` + types + `},"columns":{"type":"string","description":"Comma-separated columns from list_report_options"},"aggregation":{"type":"string","enum":["summary","daily","weekly","monthly"]},"date_preset":{"type":"string","enum":` + presets + `},"since":{"type":"string","description":"YYYY-MM-DD"},"until":{"type":"string"},"campaign_ids":{"type":"string"},"max_rows":{"type":"integer"}},"required":["account_id","report_type"],"additionalProperties":false}`)},
		{Name: "compare_periods", Description: "Compare the same columns between two date ranges, one row per campaign, ad group, or keyword.", Parameters: json.RawMessage(`{"type":"object","properties":{"account_id":{"type":"string"},"report_type":{"type":"string","enum":` + types + `},"columns":{"type":"string"},"since":{"type":"string"},"until":{"type":"string"},"compare_since":{"type":"string"},"compare_until":{"type":"string"},"campaign_ids":{"type":"string"}},"required":["account_id","report_type","since","until","compare_since","compare_until"],"additionalProperties":false}`)},
		{Name: "list_report_options", Description: "List the report types, columns and rules get_report accepts. Makes no API call.", Parameters: json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)},
	}
}

var datePresets = []string{"last_7d", "last_14d", "last_30d", "last_90d", "this_month", "last_month", "year_to_date"}

func enumJSON(values []string) string { b, _ := json.Marshal(values); return string(b) }

// Call dispatches one read-only tool call and returns JSON.
func (a *Agent) Call(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	if name == "list_report_options" {
		if err := decodeStrict(arguments, &struct{}{}); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"reportTypes": reportCatalog(), "datePresets": datePresets, "aggregations": []string{"summary", "daily", "weekly", "monthly"}, "rules": RulesSummary})
	}
	if a.client == nil {
		return nil, errors.New("Microsoft Advertising client is not configured")
	}
	switch name {
	case "list_accounts":
		if err := decodeStrict(arguments, &struct{}{}); err != nil {
			return nil, err
		}
		return a.listAccounts(ctx)
	case "list_objects":
		var args struct {
			AccountID    string `json:"account_id"`
			ObjectType   string `json:"object_type"`
			CampaignID   string `json:"campaign_id"`
			AdgroupID    string `json:"adgroup_id"`
			CampaignType string `json:"campaign_type"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.listObjects(ctx, args.AccountID, args.ObjectType, args.CampaignID, args.AdgroupID, args.CampaignType)
	case "get_report":
		var args struct {
			AccountID   string `json:"account_id"`
			ReportType  string `json:"report_type"`
			Columns     string `json:"columns"`
			Aggregation string `json:"aggregation"`
			DatePreset  string `json:"date_preset"`
			Since       string `json:"since"`
			Until       string `json:"until"`
			CampaignIDs string `json:"campaign_ids"`
			MaxRows     *int   `json:"max_rows"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.getReport(ctx, args.AccountID, args.ReportType, args.Columns, args.Aggregation, args.DatePreset, args.Since, args.Until, args.CampaignIDs, args.MaxRows)
	case "compare_periods":
		var args struct {
			AccountID    string `json:"account_id"`
			ReportType   string `json:"report_type"`
			Columns      string `json:"columns"`
			Since        string `json:"since"`
			Until        string `json:"until"`
			CompareSince string `json:"compare_since"`
			CompareUntil string `json:"compare_until"`
			CampaignIDs  string `json:"campaign_ids"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.comparePeriods(ctx, args.AccountID, args.ReportType, args.Columns, args.Since, args.Until, args.CompareSince, args.CompareUntil, args.CampaignIDs)
	}
	return nil, fmt.Errorf("unknown Microsoft Advertising tool %q", name)
}

// account validates an account ID against the optional allow-list.
func (a *Agent) account(value string) (string, error) {
	id := strings.TrimSpace(value)
	if !numericID.MatchString(id) {
		return "", errors.New("account_id must be a numeric Microsoft Advertising account ID")
	}
	if allowed := a.client.Accounts(); len(allowed) > 0 {
		for _, candidate := range allowed {
			if candidate == id {
				return id, nil
			}
		}
		return "", fmt.Errorf("account_id %s is not in MSADS_ACCOUNT_IDS", id)
	}
	return id, nil
}

func (a *Agent) needCustomer() error {
	if a.client.CustomerID() == "" {
		return errors.New("set MSADS_CUSTOMER_ID to your Microsoft Advertising customer ID (list_accounts shows it as ParentCustomerId)")
	}
	return nil
}

func (a *Agent) listAccounts(ctx context.Context) (json.RawMessage, error) {
	user, err := a.client.Post(ctx, ServiceClientCent, "CustomerManagement/v13/User/Query", "", map[string]any{})
	if err != nil {
		return nil, err
	}
	var parsed struct {
		User struct {
			ID json.Number `json:"Id"`
		} `json:"User"`
	}
	if err := json.Unmarshal(user, &parsed); err != nil || parsed.User.ID.String() == "" {
		return nil, errors.New("could not read the signed-in user from Microsoft Advertising")
	}
	body := map[string]any{
		"Predicates": []map[string]string{{"Field": "UserId", "Operator": "Equals", "Value": parsed.User.ID.String()}},
		"PageInfo":   map[string]int{"Index": 0, "Size": 100},
	}
	accounts, err := a.client.Post(ctx, ServiceClientCent, "CustomerManagement/v13/Accounts/Search", "", body)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"data": json.RawMessage(accounts)})
}

var objectPaths = map[string]string{"campaigns": "CampaignManagement/v13/Campaigns/QueryByAccountId", "adgroups": "CampaignManagement/v13/AdGroups/QueryByCampaignId", "ads": "CampaignManagement/v13/Ads/QueryByAdGroupId"}

var campaignTypePattern = regexp.MustCompile(`^[A-Za-z]+( [A-Za-z]+){0,9}$`)

// adTypes are the ad types Microsoft requires in the Ads query.
var adTypes = []string{"Text", "Image", "Product", "AppInstall", "ExpandedText", "DynamicSearch", "ResponsiveAd", "ResponsiveSearch"}

func (a *Agent) listObjects(ctx context.Context, accountID, objectType, campaignID, adgroupID, campaignType string) (json.RawMessage, error) {
	id, err := a.account(accountID)
	if err != nil {
		return nil, err
	}
	if err := a.needCustomer(); err != nil {
		return nil, err
	}
	path, ok := objectPaths[objectType]
	if !ok {
		return nil, errors.New("object_type must be campaigns, adgroups, or ads")
	}
	var body map[string]any
	switch objectType {
	case "campaigns":
		if campaignID != "" || adgroupID != "" {
			return nil, errors.New("campaign_id and adgroup_id apply to adgroups and ads, not campaigns")
		}
		body = map[string]any{"AccountId": id}
		if campaignType = strings.TrimSpace(campaignType); campaignType != "" {
			if !campaignTypePattern.MatchString(campaignType) {
				return nil, errors.New("campaign_type must be space-separated words such as \"Search Audience\"")
			}
			body["CampaignType"] = campaignType
		}
	case "adgroups":
		if !numericID.MatchString(campaignID) {
			return nil, errors.New("campaign_id (numeric) is required to list ad groups")
		}
		if adgroupID != "" || campaignType != "" {
			return nil, errors.New("only campaign_id applies to adgroups")
		}
		body = map[string]any{"CampaignId": campaignID}
	case "ads":
		if !numericID.MatchString(adgroupID) {
			return nil, errors.New("adgroup_id (numeric) is required to list ads")
		}
		if campaignID != "" || campaignType != "" {
			return nil, errors.New("only adgroup_id applies to ads")
		}
		body = map[string]any{"AdGroupId": adgroupID, "AdTypes": adTypes}
	}
	data, err := a.client.Post(ctx, ServiceCampaign, path, id, body)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"data": json.RawMessage(data)})
}

type dateRange struct{ start, end time.Time }

func (d dateRange) days() int { return int(d.end.Sub(d.start).Hours()/24) + 1 }
func (d dateRange) label() map[string]string {
	return map[string]string{"since": d.start.Format("2006-01-02"), "until": d.end.Format("2006-01-02")}
}

var datePattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func parseDate(name, value string) (time.Time, error) {
	if !datePattern.MatchString(value) {
		return time.Time{}, fmt.Errorf("%s must be YYYY-MM-DD", name)
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s is not a valid date", name)
	}
	return parsed, nil
}

func (a *Agent) resolveRange(preset, since, until string) (dateRange, error) {
	today := a.now().UTC()
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if preset != "" && (since != "" || until != "") {
		return dateRange{}, errors.New("use either date_preset or since/until, not both")
	}
	if preset == "" && since == "" && until == "" {
		preset = "last_30d"
	}
	var result dateRange
	if preset != "" {
		yesterday := today.AddDate(0, 0, -1)
		switch preset {
		case "last_7d", "last_14d", "last_30d", "last_90d":
			n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(preset, "last_"), "d"))
			result = dateRange{yesterday.AddDate(0, 0, 1-n), yesterday}
		case "this_month":
			result = dateRange{time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC), today}
		case "last_month":
			first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
			result = dateRange{first.AddDate(0, -1, 0), first.AddDate(0, 0, -1)}
		case "year_to_date":
			result = dateRange{time.Date(today.Year(), 1, 1, 0, 0, 0, 0, time.UTC), today}
		default:
			return dateRange{}, fmt.Errorf("date_preset %q is not supported", preset)
		}
	} else {
		if since == "" {
			return dateRange{}, errors.New("since is required when using explicit dates")
		}
		start, err := parseDate("since", since)
		if err != nil {
			return dateRange{}, err
		}
		end := today
		if until != "" {
			if end, err = parseDate("until", until); err != nil {
				return dateRange{}, err
			}
		}
		result = dateRange{start, end}
	}
	if result.end.Before(result.start) {
		return dateRange{}, errors.New("until must not be before since")
	}
	if result.end.After(today) {
		return dateRange{}, errors.New("until cannot be in the future")
	}
	if result.days() > maxDateRangeDays {
		return dateRange{}, fmt.Errorf("date range is %d days; the maximum is %d", result.days(), maxDateRangeDays)
	}
	return result, nil
}

type reportJob struct {
	account     string
	reportType  ReportType
	columns     []string
	aggregation string
	period      dateRange
	campaigns   []string
	maxRows     int
}

func (a *Agent) buildJob(accountID, reportType, columns, aggregation, preset, since, until, campaignIDs string, maxRows *int) (reportJob, error) {
	id, err := a.account(accountID)
	if err != nil {
		return reportJob{}, err
	}
	if err := a.needCustomer(); err != nil {
		return reportJob{}, err
	}
	kind, ok := reportTypes[reportType]
	if !ok {
		return reportJob{}, fmt.Errorf("report_type must be one of %s", strings.Join(reportTypeNames(), ", "))
	}
	if aggregation == "" {
		aggregation = "summary"
	}
	if _, ok := aggregations[aggregation]; !ok {
		return reportJob{}, errors.New("aggregation must be summary, daily, weekly, or monthly")
	}
	list, err := kind.resolveColumns(columns, aggregation)
	if err != nil {
		return reportJob{}, err
	}
	period, err := a.resolveRange(preset, since, until)
	if err != nil {
		return reportJob{}, err
	}
	campaigns, err := idList(campaignIDs, "campaign_ids")
	if err != nil {
		return reportJob{}, err
	}
	job := reportJob{account: id, reportType: kind, columns: list, aggregation: aggregation, period: period, campaigns: campaigns}
	if maxRows != nil {
		if *maxRows < 1 || *maxRows > maxRowsReturned {
			return reportJob{}, fmt.Errorf("max_rows must be from 1 to %d", maxRowsReturned)
		}
		job.maxRows = *maxRows
	}
	return job, nil
}

func idList(value, name string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var ids []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if !numericID.MatchString(item) {
			return nil, fmt.Errorf("%s must be comma-separated numeric IDs", name)
		}
		ids = append(ids, item)
	}
	if len(ids) > 300 {
		return nil, fmt.Errorf("%s accepts at most 300 IDs", name)
	}
	return ids, nil
}

func (j reportJob) request() map[string]any {
	day := func(t time.Time) map[string]int {
		return map[string]int{"Day": t.Day(), "Month": int(t.Month()), "Year": t.Year()}
	}
	scope := map[string]any{"AccountIds": []string{j.account}}
	if len(j.campaigns) > 0 {
		var campaigns []map[string]string
		for _, id := range j.campaigns {
			campaigns = append(campaigns, map[string]string{"AccountId": j.account, "CampaignId": id})
		}
		scope["Campaigns"] = campaigns
	}
	request := map[string]any{
		"Type":                   j.reportType.requestType,
		"Format":                 "Csv",
		"FormatVersion":          "2.0",
		"ReportName":             "evuedit report",
		"ReturnOnlyCompleteData": false,
		"ExcludeColumnHeaders":   false,
		"ExcludeReportHeader":    true,
		"ExcludeReportFooter":    true,
		"Aggregation":            aggregations[j.aggregation],
		"Columns":                j.columns,
		"Scope":                  scope,
		"Time":                   map[string]any{"CustomDateRangeStart": day(j.period.start), "CustomDateRangeEnd": day(j.period.end)},
	}
	if j.maxRows > 0 && j.reportType.requestType == "KeywordPerformanceReportRequest" {
		request["MaxRows"] = j.maxRows
	}
	return request
}

// run submits the report, polls until it is ready, downloads and parses it.
func (a *Agent) run(ctx context.Context, job reportJob) (reportResult, error) {
	submitted, err := a.client.Post(ctx, ServiceReporting, "Reporting/v13/GenerateReport/Submit", job.account, map[string]any{"ReportRequest": job.request()})
	if err != nil {
		return reportResult{}, err
	}
	var submit struct {
		ReportRequestID string `json:"ReportRequestId"`
	}
	if err := json.Unmarshal(submitted, &submit); err != nil || submit.ReportRequestID == "" {
		return reportResult{}, errors.New("Microsoft Advertising did not return a report request ID")
	}
	deadline := time.Now().Add(a.client.pollTotal)
	wait := a.client.pollEvery
	for {
		polled, err := a.client.Post(ctx, ServiceReporting, "Reporting/v13/GenerateReport/Poll", job.account, map[string]string{"ReportRequestId": submit.ReportRequestID})
		if err != nil {
			return reportResult{}, fmt.Errorf("poll report %s: %w", submit.ReportRequestID, err)
		}
		var status struct {
			ReportRequestStatus struct {
				Status            string `json:"Status"`
				ReportDownloadURL string `json:"ReportDownloadUrl"`
			} `json:"ReportRequestStatus"`
		}
		if err := json.Unmarshal(polled, &status); err != nil {
			return reportResult{}, fmt.Errorf("decode report status: %w", err)
		}
		switch status.ReportRequestStatus.Status {
		case "Success":
			if status.ReportRequestStatus.ReportDownloadURL == "" {
				return reportResult{requestID: submit.ReportRequestID}, nil // no data for this period
			}
			file, err := a.client.Download(ctx, status.ReportRequestStatus.ReportDownloadURL)
			if err != nil {
				return reportResult{}, err
			}
			result, err := parseCSV(file)
			result.requestID = submit.ReportRequestID
			return result, err
		case "Pending":
		default:
			return reportResult{}, fmt.Errorf("Microsoft Advertising could not build the report (status %q, request %s); submit it again", status.ReportRequestStatus.Status, submit.ReportRequestID)
		}
		if time.Now().Add(wait).After(deadline) {
			return reportResult{}, fmt.Errorf("report %s is not ready after %s; run the request again later", submit.ReportRequestID, a.client.pollTotal)
		}
		select {
		case <-ctx.Done():
			return reportResult{}, ctx.Err()
		case <-time.After(wait):
		}
		if wait *= 2; wait > maxPollEvery {
			wait = maxPollEvery
		}
	}
}

type reportResult struct {
	requestID string
	rows      []map[string]string
	truncated bool
}

// parseCSV reads a report CSV: a column header row followed by data rows. Metadata
// and footer lines (which have a different number of fields) are skipped.
func parseCSV(data []byte) (reportResult, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	records, err := reader.ReadAll()
	if err != nil {
		return reportResult{}, fmt.Errorf("read report CSV: %w", err)
	}
	var header []string
	var result reportResult
	for _, record := range records {
		if len(record) == 0 || len(record) == 1 && strings.TrimSpace(record[0]) == "" {
			continue
		}
		if header == nil {
			header = record
			continue
		}
		if len(record) != len(header) {
			continue
		}
		if len(result.rows) >= maxRowsReturned {
			result.truncated = true
			break
		}
		row := make(map[string]string, len(header))
		for i, name := range header {
			row[name] = record[i]
		}
		result.rows = append(result.rows, row)
	}
	return result, nil
}

func (a *Agent) getReport(ctx context.Context, accountID, reportType, columns, aggregation, preset, since, until, campaignIDs string, maxRows *int) (json.RawMessage, error) {
	job, err := a.buildJob(accountID, reportType, columns, aggregation, preset, since, until, campaignIDs, maxRows)
	if err != nil {
		return nil, err
	}
	result, err := a.run(ctx, job)
	if err != nil {
		return nil, err
	}
	rows := result.rows
	if rows == nil {
		rows = []map[string]string{}
	}
	return json.Marshal(map[string]any{
		"reportRequestId": result.requestID,
		"request":         map[string]any{"reportType": reportType, "aggregation": job.aggregation, "columns": job.columns, "dateRange": job.period.label()},
		"rows":            rows, "rowCount": len(rows), "truncated": result.truncated,
	})
}

func (a *Agent) comparePeriods(ctx context.Context, accountID, reportType, columns, since, until, compareSince, compareUntil, campaignIDs string) (json.RawMessage, error) {
	if since == "" || until == "" || compareSince == "" || compareUntil == "" {
		return nil, errors.New("compare_periods needs since, until, compare_since and compare_until")
	}
	current, err := a.buildJob(accountID, reportType, columns, "summary", "", since, until, campaignIDs, nil)
	if err != nil {
		return nil, err
	}
	previous, err := a.buildJob(accountID, reportType, columns, "summary", "", compareSince, compareUntil, campaignIDs, nil)
	if err != nil {
		return nil, fmt.Errorf("compare period: %w", err)
	}
	for _, job := range []*reportJob{&current, &previous} {
		job.columns = withColumns(job.reportType.keyColumns, job.columns)
	}
	currentResult, err := a.run(ctx, current)
	if err != nil {
		return nil, err
	}
	previousResult, err := a.run(ctx, previous)
	if err != nil {
		return nil, err
	}
	key := func(row map[string]string) string {
		parts := make([]string, 0, len(current.reportType.keyColumns))
		for _, column := range current.reportType.keyColumns {
			parts = append(parts, row[column])
		}
		return strings.Join(parts, "|")
	}
	index := func(rows []map[string]string) map[string]map[string]string {
		result := map[string]map[string]string{}
		for _, row := range rows {
			result[key(row)] = row
		}
		return result
	}
	curRows, prevRows := index(currentResult.rows), index(previousResult.rows)
	keys := map[string]bool{}
	for k := range curRows {
		keys[k] = true
	}
	for k := range prevRows {
		keys[k] = true
	}
	ordered := make([]string, 0, len(keys))
	for k := range keys {
		ordered = append(ordered, k)
	}
	sort.Strings(ordered)
	changes := make([]map[string]any, 0, len(ordered))
	for _, k := range ordered {
		metrics := map[string]any{}
		for _, column := range current.columns {
			if !statColumns[column] {
				continue
			}
			c, hasCur := number(curRows[k][column])
			p, hasPrev := number(prevRows[k][column])
			entry := map[string]any{}
			if hasCur {
				entry["current"] = c
			}
			if hasPrev {
				entry["previous"] = p
			}
			if hasCur && hasPrev {
				entry["change"] = round(c - p)
				if p != 0 {
					entry["changePercent"] = round((c - p) / math.Abs(p) * 100)
				}
			}
			if len(entry) > 0 {
				metrics[column] = entry
			}
		}
		identity := map[string]string{}
		source := curRows[k]
		if source == nil {
			source = prevRows[k]
		}
		for _, column := range current.reportType.keyColumns {
			identity[column] = source[column]
		}
		changes = append(changes, map[string]any{"key": identity, "metrics": metrics})
	}
	return json.Marshal(map[string]any{
		"reportType": reportType,
		"current":    map[string]any{"dateRange": current.period.label(), "rowCount": len(currentResult.rows), "truncated": currentResult.truncated},
		"previous":   map[string]any{"dateRange": previous.period.label(), "rowCount": len(previousResult.rows), "truncated": previousResult.truncated},
		"changes":    changes,
	})
}

// number parses Microsoft's numeric cells (FormatVersion 2.0, plus a trailing % for rates).
func number(text string) (float64, bool) {
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "%"))
	if text == "" || text == "--" {
		return 0, false
	}
	value, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", ""), 64)
	return value, err == nil
}

func round(value float64) float64 { return math.Round(value*10000) / 10000 }

func decodeStrict(raw json.RawMessage, into any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}
