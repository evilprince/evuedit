package evutiktok

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PlatformTikTok identifies the platform this agent covers.
const PlatformTikTok = "tiktok"

// Agent is the read-only TikTok Ads tool set for the evutiktok agent. Every tool
// issues GET requests only; nothing here can create, change, or delete.
type Agent struct {
	client *Client
	now    func() time.Time
}

func NewAgent(client *Client) *Agent { return &Agent{client: client, now: time.Now} }

func (a *Agent) Name() string     { return "evutiktok" }
func (a *Agent) Platform() string { return PlatformTikTok }

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolDefinitions returns the read-only tool registry exposed to an LLM loop.
func (a *Agent) ToolDefinitions() []ToolDefinition {
	levels := enumJSON(levelNames())
	return []ToolDefinition{
		{Name: "list_advertisers", Description: "List the TikTok advertiser accounts named in TIKTOK_ADVERTISER_IDS, with name, currency, timezone and status.", Parameters: json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)},
		{Name: "get_advertiser_info", Description: "Get details of one advertiser account.", Parameters: json.RawMessage(`{"type":"object","properties":{"advertiser_id":{"type":"string"}},"required":["advertiser_id"],"additionalProperties":false}`)},
		{Name: "list_objects", Description: "List campaigns, ad groups, or ads of an advertiser account.", Parameters: json.RawMessage(`{"type":"object","properties":{"advertiser_id":{"type":"string"},"object_type":{"type":"string","enum":["campaigns","adgroups","ads"]},"status":{"type":"string","enum":["ENABLE","DISABLE","DELETE"],"description":"Campaigns only"},"campaign_ids":{"type":"string","description":"Comma-separated; ad groups and ads"},"adgroup_ids":{"type":"string","description":"Comma-separated; ads only"},"fields":{"type":"string"},"page":{"type":"integer"},"page_size":{"type":"integer"}},"required":["advertiser_id","object_type"],"additionalProperties":false}`)},
		{Name: "get_insights", Description: "Get a performance report (spend, impressions, clicks, CTR, CPC, CPM, reach, video and conversion metrics) at advertiser, campaign, ad group or ad level.", Parameters: json.RawMessage(`{"type":"object","properties":{"advertiser_id":{"type":"string"},"data_level":{"type":"string","enum":` + levels + `},"metrics":{"type":"string","description":"Comma-separated metric keys from list_report_options"},"time_granularity":{"type":"string","enum":["total","day","hour","lifetime"]},"breakdowns":{"type":"string","description":"country_code"},"date_preset":{"type":"string","enum":` + presetEnum() + `},"since":{"type":"string","description":"YYYY-MM-DD"},"until":{"type":"string"},"campaign_ids":{"type":"string"},"adgroup_ids":{"type":"string"},"ad_ids":{"type":"string"},"page":{"type":"integer"},"page_size":{"type":"integer"}},"required":["advertiser_id"],"additionalProperties":false}`)},
		{Name: "compare_periods", Description: "Compare the same metrics between two date ranges, one row per campaign, ad group or ad, with the change per metric.", Parameters: json.RawMessage(`{"type":"object","properties":{"advertiser_id":{"type":"string"},"data_level":{"type":"string","enum":` + levels + `},"metrics":{"type":"string"},"since":{"type":"string"},"until":{"type":"string"},"compare_since":{"type":"string"},"compare_until":{"type":"string"},"campaign_ids":{"type":"string"},"adgroup_ids":{"type":"string"},"ad_ids":{"type":"string"}},"required":["advertiser_id","since","until","compare_since","compare_until"],"additionalProperties":false}`)},
		{Name: "list_report_options", Description: "List the data levels, metrics and rules get_insights accepts. Makes no API call.", Parameters: json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)},
	}
}

var (
	fieldPattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,60}$`)
	idListPattern = regexp.MustCompile(`^[0-9]{5,25}$`)
	datePattern   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

var datePresets = []string{"last_7d", "last_14d", "last_30d", "last_90d", "this_month", "last_month", "year_to_date"}

func presetEnum() string { return enumJSON(datePresets) }

func enumJSON(values []string) string { b, _ := json.Marshal(values); return string(b) }

func levelNames() []string {
	names := make([]string, len(levelCatalog))
	for i, level := range levelCatalog {
		names[i] = level.Name
	}
	return names
}

var defaultObjectFields = map[string]string{
	"campaigns": "campaign_id,campaign_name,objective_type,operation_status,secondary_status,budget,budget_mode,create_time",
	"adgroups":  "adgroup_id,adgroup_name,campaign_id,operation_status,secondary_status,budget,budget_mode,optimization_goal,create_time",
	"ads":       "ad_id,ad_name,adgroup_id,campaign_id,operation_status,secondary_status,create_time",
}

var objectEndpoints = map[string]string{"campaigns": "campaign/get", "adgroups": "adgroup/get", "ads": "ad/get"}

// Call dispatches one read-only tool call and returns JSON.
func (a *Agent) Call(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	if name == "list_report_options" {
		if err := decodeStrict(arguments, &struct{}{}); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{
			"levels": levelCatalog, "metrics": metricCatalog, "defaultMetrics": defaultMetrics,
			"timeGranularities": []string{"total", "day", "hour", "lifetime"}, "breakdowns": []string{"country_code"},
			"datePresets": datePresets, "rules": RulesSummary,
		})
	}
	if a.client == nil {
		return nil, errors.New("TikTok client is not configured")
	}
	switch name {
	case "list_advertisers":
		if err := decodeStrict(arguments, &struct{}{}); err != nil {
			return nil, err
		}
		ids := a.client.Advertisers()
		if len(ids) == 0 {
			return nil, errors.New("set TIKTOK_ADVERTISER_IDS to a comma-separated list of advertiser IDs; evutiktok lists those accounts and does not use the app secret")
		}
		return a.info(ctx, ids)
	case "get_advertiser_info":
		var args struct {
			AdvertiserID string `json:"advertiser_id"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		id, err := a.advertiser(args.AdvertiserID)
		if err != nil {
			return nil, err
		}
		return a.info(ctx, []string{id})
	case "list_objects":
		var args struct {
			AdvertiserID string `json:"advertiser_id"`
			ObjectType   string `json:"object_type"`
			Status       string `json:"status"`
			CampaignIDs  string `json:"campaign_ids"`
			AdgroupIDs   string `json:"adgroup_ids"`
			Fields       string `json:"fields"`
			Page         *int   `json:"page"`
			PageSize     *int   `json:"page_size"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.listObjects(ctx, args.AdvertiserID, args.ObjectType, args.Status, args.CampaignIDs, args.AdgroupIDs, args.Fields, args.Page, args.PageSize)
	case "get_insights":
		var args struct {
			AdvertiserID    string `json:"advertiser_id"`
			DataLevel       string `json:"data_level"`
			Metrics         string `json:"metrics"`
			TimeGranularity string `json:"time_granularity"`
			Breakdowns      string `json:"breakdowns"`
			DatePreset      string `json:"date_preset"`
			Since           string `json:"since"`
			Until           string `json:"until"`
			CampaignIDs     string `json:"campaign_ids"`
			AdgroupIDs      string `json:"adgroup_ids"`
			AdIDs           string `json:"ad_ids"`
			Page            *int   `json:"page"`
			PageSize        *int   `json:"page_size"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.insights(ctx, args.AdvertiserID, args.DataLevel, args.Metrics, args.TimeGranularity, args.Breakdowns, args.DatePreset, args.Since, args.Until, args.CampaignIDs, args.AdgroupIDs, args.AdIDs, args.Page, args.PageSize)
	case "compare_periods":
		var args struct {
			AdvertiserID string `json:"advertiser_id"`
			DataLevel    string `json:"data_level"`
			Metrics      string `json:"metrics"`
			Since        string `json:"since"`
			Until        string `json:"until"`
			CompareSince string `json:"compare_since"`
			CompareUntil string `json:"compare_until"`
			CampaignIDs  string `json:"campaign_ids"`
			AdgroupIDs   string `json:"adgroup_ids"`
			AdIDs        string `json:"ad_ids"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.comparePeriods(ctx, args)
	default:
		return nil, fmt.Errorf("unknown TikTok Ads tool %q", name)
	}
}

// advertiser validates an advertiser ID and, when TIKTOK_ADVERTISER_IDS is set,
// refuses any account outside that list.
func (a *Agent) advertiser(value string) (string, error) {
	id := strings.TrimSpace(value)
	if !advertiserPattern.MatchString(id) {
		return "", errors.New("advertiser_id must be a numeric TikTok advertiser ID")
	}
	if allowed := a.client.Advertisers(); len(allowed) > 0 {
		for _, candidate := range allowed {
			if candidate == id {
				return id, nil
			}
		}
		return "", fmt.Errorf("advertiser_id %s is not in TIKTOK_ADVERTISER_IDS", id)
	}
	return id, nil
}

func (a *Agent) info(ctx context.Context, ids []string) (json.RawMessage, error) {
	encoded, _ := json.Marshal(ids)
	response, err := a.client.Get(ctx, "advertiser/info", url.Values{"advertiser_ids": {string(encoded)}})
	if err != nil {
		return nil, err
	}
	return wrap(response)
}

func wrap(response *Response) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"requestId": response.RequestID, "data": response.Data})
}

func (a *Agent) listObjects(ctx context.Context, advertiserID, objectType, status, campaignIDs, adgroupIDs, fields string, page, pageSize *int) (json.RawMessage, error) {
	id, err := a.advertiser(advertiserID)
	if err != nil {
		return nil, err
	}
	endpoint, ok := objectEndpoints[objectType]
	if !ok {
		return nil, errors.New("object_type must be campaigns, adgroups, or ads")
	}
	campaigns, err := idList(campaignIDs, "campaign_ids")
	if err != nil {
		return nil, err
	}
	adgroups, err := idList(adgroupIDs, "adgroup_ids")
	if err != nil {
		return nil, err
	}
	filtering := map[string]any{}
	switch objectType {
	case "campaigns":
		if len(campaigns) > 0 || len(adgroups) > 0 {
			return nil, errors.New("campaign_ids and adgroup_ids filter ad groups and ads, not campaigns")
		}
		if status != "" {
			if status != "ENABLE" && status != "DISABLE" && status != "DELETE" {
				return nil, errors.New("status must be ENABLE, DISABLE, or DELETE")
			}
			filtering["status"] = "CAMPAIGN_STATUS_" + status
		}
	case "adgroups":
		if status != "" || len(adgroups) > 0 {
			return nil, errors.New("status applies to campaigns only and adgroup_ids to ads only")
		}
		if len(campaigns) > 0 {
			filtering["campaign_ids"] = campaigns
		}
	case "ads":
		if status != "" {
			return nil, errors.New("status applies to campaigns only")
		}
		if len(campaigns) > 0 {
			filtering["campaign_ids"] = campaigns
		}
		if len(adgroups) > 0 {
			filtering["adgroup_ids"] = adgroups
		}
		// Without this TikTok hides archived and deleted ads from /ad/get/.
		filtering["primary_status"] = "STATUS_ALL"
	}
	fieldList, err := fieldNames(fields, defaultObjectFields[objectType])
	if err != nil {
		return nil, err
	}
	params := url.Values{"advertiser_id": {id}}
	encodedFields, _ := json.Marshal(fieldList)
	params.Set("fields", string(encodedFields))
	if len(filtering) > 0 {
		encodedFilter, _ := json.Marshal(filtering)
		params.Set("filtering", string(encodedFilter))
	}
	if err := addPaging(params, page, pageSize, 100); err != nil {
		return nil, err
	}
	response, err := a.client.Get(ctx, endpoint, params)
	if err != nil {
		return nil, err
	}
	return wrap(response)
}

// dateRange is an inclusive range of calendar days.
type dateRange struct{ start, end time.Time }

func (d dateRange) days() int { return int(d.end.Sub(d.start).Hours()/24) + 1 }

func (d dateRange) label() map[string]string {
	return map[string]string{"since": d.start.Format("2006-01-02"), "until": d.end.Format("2006-01-02")}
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

type reportRequest struct {
	advertiser string
	level      Level
	metrics    []string
	dimensions []string
	lifetime   bool
	period     dateRange
	filters    []map[string]string
	page       *int
	pageSize   *int
}

func (a *Agent) buildReport(advertiserID, dataLevel, metrics, granularity, breakdowns, preset, since, until, campaignIDs, adgroupIDs, adIDs string, page, pageSize *int) (reportRequest, error) {
	id, err := a.advertiser(advertiserID)
	if err != nil {
		return reportRequest{}, err
	}
	if dataLevel == "" {
		dataLevel = "AUCTION_CAMPAIGN"
	}
	level, ok := levelByName[dataLevel]
	if !ok {
		return reportRequest{}, fmt.Errorf("data_level must be one of %s", strings.Join(levelNames(), ", "))
	}
	list := defaultMetrics
	if strings.TrimSpace(metrics) != "" {
		list = nil
		seen := map[string]bool{}
		for _, item := range strings.Split(metrics, ",") {
			item = strings.TrimSpace(item)
			if _, known := metricByKey[item]; !known {
				return reportRequest{}, fmt.Errorf("metric %q is not supported; call list_report_options for the supported metrics", item)
			}
			if !seen[item] {
				seen[item] = true
				list = append(list, item)
			}
		}
	}
	if len(list) > maxMetrics {
		return reportRequest{}, fmt.Errorf("request at most %d metrics", maxMetrics)
	}
	if granularity == "" {
		granularity = "total"
	}
	timeDimension, ok := timeGranularities[granularity]
	if !ok {
		return reportRequest{}, errors.New("time_granularity must be total, day, hour, or lifetime")
	}
	dimensions := []string{level.IDDimension}
	if timeDimension != "" {
		dimensions = append(dimensions, timeDimension)
	}
	if strings.TrimSpace(breakdowns) != "" {
		for _, item := range strings.Split(breakdowns, ",") {
			item = strings.TrimSpace(item)
			if !breakdownDimensions[item] {
				return reportRequest{}, fmt.Errorf("breakdown %q is not supported; only country_code is", item)
			}
			dimensions = append(dimensions, item)
		}
	}
	request := reportRequest{advertiser: id, level: level, metrics: list, dimensions: dimensions, lifetime: granularity == "lifetime", page: page, pageSize: pageSize}
	if request.lifetime {
		if preset != "" || since != "" || until != "" {
			return reportRequest{}, errors.New("a lifetime report takes no dates; use time_granularity total, day, or hour for a date range")
		}
	} else {
		if request.period, err = a.resolveRange(preset, since, until); err != nil {
			return reportRequest{}, err
		}
	}
	for _, filter := range []struct{ field, value string }{{"campaign_ids", campaignIDs}, {"adgroup_ids", adgroupIDs}, {"ad_ids", adIDs}} {
		ids, err := idList(filter.value, filter.field)
		if err != nil {
			return reportRequest{}, err
		}
		if len(ids) > 0 {
			encoded, _ := json.Marshal(ids)
			request.filters = append(request.filters, map[string]string{"field_name": filter.field, "filter_type": "IN", "filter_value": string(encoded)})
		}
	}
	return request, nil
}

func (r reportRequest) params() (url.Values, error) {
	params := url.Values{"advertiser_id": {r.advertiser}, "service_type": {"AUCTION"}, "report_type": {"BASIC"}, "data_level": {r.level.Name}}
	dimensions, _ := json.Marshal(r.dimensions)
	metrics, _ := json.Marshal(r.metrics)
	params.Set("dimensions", string(dimensions))
	params.Set("metrics", string(metrics))
	if r.lifetime {
		params.Set("query_lifetime", "true")
	} else {
		params.Set("start_date", r.period.start.Format("2006-01-02"))
		params.Set("end_date", r.period.end.Format("2006-01-02"))
	}
	if len(r.filters) > 0 {
		encoded, _ := json.Marshal(r.filters)
		params.Set("filtering", string(encoded))
	}
	if err := addPaging(params, r.page, r.pageSize, 1000); err != nil {
		return nil, err
	}
	return params, nil
}

func (a *Agent) insights(ctx context.Context, advertiserID, dataLevel, metrics, granularity, breakdowns, preset, since, until, campaignIDs, adgroupIDs, adIDs string, page, pageSize *int) (json.RawMessage, error) {
	request, err := a.buildReport(advertiserID, dataLevel, metrics, granularity, breakdowns, preset, since, until, campaignIDs, adgroupIDs, adIDs, page, pageSize)
	if err != nil {
		return nil, err
	}
	params, err := request.params()
	if err != nil {
		return nil, err
	}
	response, err := a.client.Get(ctx, "report/integrated/get", params)
	if err != nil {
		return nil, err
	}
	summary := map[string]any{"dataLevel": request.level.Name, "dimensions": request.dimensions, "metrics": request.metrics}
	if request.lifetime {
		summary["lifetime"] = true
	} else {
		summary["dateRange"] = request.period.label()
	}
	return json.Marshal(map[string]any{"requestId": response.RequestID, "request": summary, "data": response.Data})
}

type reportRow struct {
	Dimensions map[string]any `json:"dimensions"`
	Metrics    map[string]any `json:"metrics"`
}

type reportData struct {
	List     []reportRow `json:"list"`
	PageInfo struct {
		TotalNumber json.Number `json:"total_number"`
	} `json:"page_info"`
}

func (a *Agent) comparePeriods(ctx context.Context, args struct {
	AdvertiserID string `json:"advertiser_id"`
	DataLevel    string `json:"data_level"`
	Metrics      string `json:"metrics"`
	Since        string `json:"since"`
	Until        string `json:"until"`
	CompareSince string `json:"compare_since"`
	CompareUntil string `json:"compare_until"`
	CampaignIDs  string `json:"campaign_ids"`
	AdgroupIDs   string `json:"adgroup_ids"`
	AdIDs        string `json:"ad_ids"`
}) (json.RawMessage, error) {
	if args.Since == "" || args.Until == "" || args.CompareSince == "" || args.CompareUntil == "" {
		return nil, errors.New("compare_periods needs since, until, compare_since and compare_until")
	}
	size := 1000
	current, err := a.buildReport(args.AdvertiserID, args.DataLevel, args.Metrics, "total", "", "", args.Since, args.Until, args.CampaignIDs, args.AdgroupIDs, args.AdIDs, nil, &size)
	if err != nil {
		return nil, err
	}
	previous, err := a.buildReport(args.AdvertiserID, args.DataLevel, args.Metrics, "total", "", "", args.CompareSince, args.CompareUntil, args.CampaignIDs, args.AdgroupIDs, args.AdIDs, nil, &size)
	if err != nil {
		return nil, fmt.Errorf("compare period: %w", err)
	}
	currentData, err := a.fetchReport(ctx, current)
	if err != nil {
		return nil, err
	}
	previousData, err := a.fetchReport(ctx, previous)
	if err != nil {
		return nil, err
	}
	idField := current.level.IDDimension
	currentRows, previousRows := indexRows(currentData, idField), indexRows(previousData, idField)
	keys := map[string]bool{}
	for key := range currentRows {
		keys[key] = true
	}
	for key := range previousRows {
		keys[key] = true
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)
	changes := make([]map[string]any, 0, len(ordered))
	for _, key := range ordered {
		cur, prev := numbers(currentRows[key]), numbers(previousRows[key])
		metrics := map[string]any{}
		for _, name := range current.metrics {
			entry := map[string]any{}
			c, hasCur := cur[name]
			p, hasPrev := prev[name]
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
				metrics[name] = entry
			}
		}
		changes = append(changes, map[string]any{idField: key, "metrics": metrics})
	}
	return json.Marshal(map[string]any{
		"dataLevel": current.level.Name,
		"current":   map[string]any{"dateRange": current.period.label(), "rows": currentData.List, "truncated": truncated(currentData)},
		"previous":  map[string]any{"dateRange": previous.period.label(), "rows": previousData.List, "truncated": truncated(previousData)},
		"changes":   changes,
	})
}

func (a *Agent) fetchReport(ctx context.Context, request reportRequest) (reportData, error) {
	params, err := request.params()
	if err != nil {
		return reportData{}, err
	}
	response, err := a.client.Get(ctx, "report/integrated/get", params)
	if err != nil {
		return reportData{}, err
	}
	var data reportData
	decoder := json.NewDecoder(bytes.NewReader(response.Data))
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil {
		return reportData{}, fmt.Errorf("decode TikTok report: %w", err)
	}
	return data, nil
}

func truncated(data reportData) bool {
	total, err := data.PageInfo.TotalNumber.Int64()
	return err == nil && int(total) > len(data.List)
}

func indexRows(data reportData, idField string) map[string]reportRow {
	rows := map[string]reportRow{}
	for _, row := range data.List {
		if id, ok := row.Dimensions[idField]; ok {
			rows[fmt.Sprint(id)] = row
		}
	}
	return rows
}

// numbers parses TikTok's string-encoded metric values.
func numbers(row reportRow) map[string]float64 {
	result := map[string]float64{}
	for name, value := range row.Metrics {
		switch typed := value.(type) {
		case string:
			if f, err := strconv.ParseFloat(typed, 64); err == nil {
				result[name] = f
			}
		case json.Number:
			if f, err := typed.Float64(); err == nil {
				result[name] = f
			}
		}
	}
	return result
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

func idList(value, name string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var ids []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if !idListPattern.MatchString(item) {
			return nil, fmt.Errorf("%s must be comma-separated numeric TikTok IDs", name)
		}
		ids = append(ids, item)
	}
	if len(ids) > 100 {
		return nil, fmt.Errorf("%s accepts at most 100 IDs", name)
	}
	return ids, nil
}

func fieldNames(value, fallback string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		value = fallback
	}
	var fields []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if !fieldPattern.MatchString(item) {
			return nil, fmt.Errorf("field %q is not a valid TikTok field name", item)
		}
		fields = append(fields, item)
	}
	if len(fields) > 40 {
		return nil, errors.New("request at most 40 fields")
	}
	return fields, nil
}

func addPaging(params url.Values, page, pageSize *int, maxSize int) error {
	if page != nil {
		if *page < 1 || *page > 10000 {
			return errors.New("page must be from 1 to 10000")
		}
		params.Set("page", strconv.Itoa(*page))
	}
	if pageSize != nil {
		if *pageSize < 1 || *pageSize > maxSize {
			return fmt.Errorf("page_size must be from 1 to %d", maxSize)
		}
		params.Set("page_size", strconv.Itoa(*pageSize))
	}
	return nil
}
