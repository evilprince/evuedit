package evulinkedin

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

// PlatformLinkedIn identifies the platform this agent covers.
const PlatformLinkedIn = "linkedin"

// Agent is the read-only LinkedIn Ads tool set for the evulinkedin agent. Every
// tool issues GET requests only; nothing here can create, change, or delete.
type Agent struct {
	client *Client
	now    func() time.Time
}

func NewAgent(client *Client) *Agent { return &Agent{client: client, now: time.Now} }

func (a *Agent) Name() string     { return "evulinkedin" }
func (a *Agent) Platform() string { return PlatformLinkedIn }

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolDefinitions returns the read-only tool registry exposed to an LLM loop.
func (a *Agent) ToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{Name: "list_ad_accounts", Description: "List the LinkedIn ad accounts the access token can see.", Parameters: json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","description":"Comma-separated: ACTIVE, DRAFT, CANCELED, PENDING_DELETION, REMOVED"},"type":{"type":"string","enum":["BUSINESS","ENTERPRISE"]},"page_size":{"type":"integer"},"page_token":{"type":"string"}},"required":[],"additionalProperties":false}`)},
		{Name: "get_ad_account", Description: "Get details of one ad account.", Parameters: json.RawMessage(`{"type":"object","properties":{"account_id":{"type":"string","description":"Numeric ad account ID"}},"required":["account_id"],"additionalProperties":false}`)},
		{Name: "list_objects", Description: "List campaign groups, campaigns, or creatives of an ad account.", Parameters: json.RawMessage(`{"type":"object","properties":{"account_id":{"type":"string"},"object_type":{"type":"string","enum":["campaign_groups","campaigns","creatives"]},"status":{"type":"string","description":"Comma-separated statuses such as ACTIVE,PAUSED"},"campaign_group_id":{"type":"string","description":"Only campaigns in this group"},"campaign_id":{"type":"string","description":"Only creatives of this campaign"},"page_size":{"type":"integer"},"page_token":{"type":"string"}},"required":["account_id","object_type"],"additionalProperties":false}`)},
		{Name: "get_object", Description: "Get one campaign group, campaign, or creative by ID.", Parameters: json.RawMessage(`{"type":"object","properties":{"account_id":{"type":"string"},"object_type":{"type":"string","enum":["campaign_groups","campaigns","creatives"]},"object_id":{"type":"string"}},"required":["account_id","object_type","object_id"],"additionalProperties":false}`)},
		{Name: "get_analytics", Description: "Get ad performance (impressions, clicks, cost, conversions, leads, reach) pivoted by campaign, creative, account, or a member demographic, with CTR, CPM and CPC computed.", Parameters: json.RawMessage(`{"type":"object","properties":{"account_id":{"type":"string"},"pivot":{"type":"string","enum":` + pivotEnum() + `},"time_granularity":{"type":"string","enum":["ALL","DAILY","MONTHLY","YEARLY"]},"date_preset":{"type":"string","enum":` + presetEnum() + `},"since":{"type":"string","description":"YYYY-MM-DD"},"until":{"type":"string","description":"YYYY-MM-DD"},"campaign_ids":{"type":"string","description":"Comma-separated campaign IDs"},"campaign_group_ids":{"type":"string"},"metrics":{"type":"string","description":"Comma-separated LinkedIn metric names, at most 18"}},"required":["account_id"],"additionalProperties":false}`)},
		{Name: "compare_periods", Description: "Compare performance between two date ranges, pivoted the same way, with the change per metric.", Parameters: json.RawMessage(`{"type":"object","properties":{"account_id":{"type":"string"},"pivot":{"type":"string","enum":` + pivotEnum() + `},"since":{"type":"string","description":"Current period start YYYY-MM-DD"},"until":{"type":"string"},"compare_since":{"type":"string","description":"Previous period start YYYY-MM-DD"},"compare_until":{"type":"string"},"campaign_ids":{"type":"string"},"campaign_group_ids":{"type":"string"},"metrics":{"type":"string"}},"required":["account_id","since","until","compare_since","compare_until"],"additionalProperties":false}`)},
	}
}

var (
	idPattern     = regexp.MustCompile(`^[0-9]{5,20}$`)
	metricPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,60}$`)
	tokenPattern  = regexp.MustCompile(`^[A-Za-z0-9_=+/.\-]{1,1000}$`)
	datePattern   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

var pivots = []string{"ACCOUNT", "CAMPAIGN_GROUP", "CAMPAIGN", "CREATIVE", "SHARE", "COMPANY", "CONVERSION", "SERVING_LOCATION", "CARD_INDEX",
	"PLACEMENT_NAME", "IMPRESSION_DEVICE_TYPE", "MEMBER_COMPANY_SIZE", "MEMBER_INDUSTRY", "MEMBER_SENIORITY", "MEMBER_JOB_TITLE",
	"MEMBER_JOB_FUNCTION", "MEMBER_COUNTRY_V2", "MEMBER_REGION_V2", "MEMBER_COMPANY", "MEMBER_DESIGNATED_MARKET_AREA"}

var datePresets = []string{"last_7d", "last_14d", "last_30d", "last_90d", "this_month", "last_month", "year_to_date"}

func pivotEnum() string          { return enumJSON(pivots) }
func presetEnum() string         { return enumJSON(datePresets) }
func enumJSON(v []string) string { b, _ := json.Marshal(v); return string(b) }

func set(values ...string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
}

var (
	pivotSet       = set(pivots...)
	granularities  = set("ALL", "DAILY", "MONTHLY", "YEARLY")
	accountStatus  = set("ACTIVE", "DRAFT", "CANCELED", "PENDING_DELETION", "REMOVED")
	accountTypes   = set("BUSINESS", "ENTERPRISE")
	campaignStatus = set("ACTIVE", "PAUSED", "ARCHIVED", "COMPLETED", "CANCELED", "DRAFT", "PENDING_DELETION", "REMOVED")
	groupStatus    = set("ACTIVE", "ARCHIVED", "CANCELED", "DRAFT", "PAUSED", "PENDING_DELETION", "REMOVED")
	creativeStatus = set("ACTIVE", "PAUSED", "DRAFT", "ARCHIVED", "CANCELED", "PENDING_DELETION", "REMOVED")
	objectTypes    = set("campaign_groups", "campaigns", "creatives")
)

const maxMetrics = 18 // LinkedIn allows 20 per request; pivotValues and dateRange count too

// defaultMetrics avoids approximateMemberReach, which demographic pivots reject
// and which is capped at 92-day ranges.
var defaultMetrics = []string{"impressions", "clicks", "landingPageClicks", "totalEngagements", "costInLocalCurrency", "costInUsd", "externalWebsiteConversions", "oneClickLeads"}

// Call dispatches one read-only tool call and returns the sanitized LinkedIn JSON.
func (a *Agent) Call(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	switch name {
	case "list_ad_accounts":
		var args struct {
			Status    string `json:"status"`
			Type      string `json:"type"`
			PageSize  *int   `json:"page_size"`
			PageToken string `json:"page_token"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		var search []string
		if args.Status != "" {
			list, err := upperList(args.Status, accountStatus, "status")
			if err != nil {
				return nil, err
			}
			search = append(search, "status:(values:List("+list+"))")
		}
		if args.Type != "" {
			if !accountTypes[args.Type] {
				return nil, errors.New("type must be BUSINESS or ENTERPRISE")
			}
			search = append(search, "type:(values:List("+args.Type+"))")
		}
		query, err := finderQuery("search", search, args.PageSize, args.PageToken, 1000)
		if err != nil {
			return nil, err
		}
		return a.client.Get(ctx, "rest/adAccounts", query, false)
	case "get_ad_account":
		var args struct {
			AccountID string `json:"account_id"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		id, err := accountID(args.AccountID)
		if err != nil {
			return nil, err
		}
		return a.client.Get(ctx, "rest/adAccounts/"+id, "", false)
	case "list_objects":
		var args struct {
			AccountID       string `json:"account_id"`
			ObjectType      string `json:"object_type"`
			Status          string `json:"status"`
			CampaignGroupID string `json:"campaign_group_id"`
			CampaignID      string `json:"campaign_id"`
			PageSize        *int   `json:"page_size"`
			PageToken       string `json:"page_token"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.listObjects(ctx, args.AccountID, args.ObjectType, args.Status, args.CampaignGroupID, args.CampaignID, args.PageSize, args.PageToken)
	case "get_object":
		var args struct {
			AccountID  string `json:"account_id"`
			ObjectType string `json:"object_type"`
			ObjectID   string `json:"object_id"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		acct, err := accountID(args.AccountID)
		if err != nil {
			return nil, err
		}
		if !idPattern.MatchString(strings.TrimSpace(args.ObjectID)) {
			return nil, errors.New("object_id must be a numeric LinkedIn ID")
		}
		id := strings.TrimSpace(args.ObjectID)
		switch args.ObjectType {
		case "campaign_groups":
			return a.client.Get(ctx, "rest/adAccounts/"+acct+"/adCampaignGroups/"+id, "", false)
		case "campaigns":
			return a.client.Get(ctx, "rest/adAccounts/"+acct+"/adCampaigns/"+id, "", false)
		case "creatives":
			return a.client.Get(ctx, "rest/adAccounts/"+acct+"/creatives/"+urn("sponsoredCreative", id), "", false)
		}
		return nil, errors.New("object_type must be campaign_groups, campaigns, or creatives")
	case "get_analytics":
		var args struct {
			AccountID        string `json:"account_id"`
			Pivot            string `json:"pivot"`
			TimeGranularity  string `json:"time_granularity"`
			DatePreset       string `json:"date_preset"`
			Since            string `json:"since"`
			Until            string `json:"until"`
			CampaignIDs      string `json:"campaign_ids"`
			CampaignGroupIDs string `json:"campaign_group_ids"`
			Metrics          string `json:"metrics"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.getAnalytics(ctx, args.AccountID, args.Pivot, args.TimeGranularity, args.DatePreset, args.Since, args.Until, args.CampaignIDs, args.CampaignGroupIDs, args.Metrics)
	case "compare_periods":
		var args struct {
			AccountID        string `json:"account_id"`
			Pivot            string `json:"pivot"`
			Since            string `json:"since"`
			Until            string `json:"until"`
			CompareSince     string `json:"compare_since"`
			CompareUntil     string `json:"compare_until"`
			CampaignIDs      string `json:"campaign_ids"`
			CampaignGroupIDs string `json:"campaign_group_ids"`
			Metrics          string `json:"metrics"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.comparePeriods(ctx, args.AccountID, args.Pivot, args.Since, args.Until, args.CompareSince, args.CompareUntil, args.CampaignIDs, args.CampaignGroupIDs, args.Metrics)
	default:
		return nil, fmt.Errorf("unknown LinkedIn Ads tool %q", name)
	}
}

func (a *Agent) listObjects(ctx context.Context, account, objectType, status, groupID, campaignID string, pageSize *int, pageToken string) (json.RawMessage, error) {
	acct, err := accountID(account)
	if err != nil {
		return nil, err
	}
	base := "rest/adAccounts/" + acct + "/"
	switch objectType {
	case "campaign_groups":
		if groupID != "" || campaignID != "" {
			return nil, errors.New("campaign_group_id and campaign_id do not apply to campaign groups")
		}
		var search []string
		if status != "" {
			list, err := upperList(status, groupStatus, "status")
			if err != nil {
				return nil, err
			}
			search = append(search, "status:(values:List("+list+"))")
		}
		query, err := finderQuery("search", search, pageSize, pageToken, 1000)
		if err != nil {
			return nil, err
		}
		return a.client.Get(ctx, base+"adCampaignGroups", query, false)
	case "campaigns":
		if campaignID != "" {
			return nil, errors.New("campaign_id only applies to creatives")
		}
		var search []string
		if status != "" {
			list, err := upperList(status, campaignStatus, "status")
			if err != nil {
				return nil, err
			}
			search = append(search, "status:(values:List("+list+"))")
		}
		if groupID != "" {
			if !idPattern.MatchString(strings.TrimSpace(groupID)) {
				return nil, errors.New("campaign_group_id must be a numeric LinkedIn ID")
			}
			search = append(search, "campaignGroup:(values:List("+urn("sponsoredCampaignGroup", strings.TrimSpace(groupID))+"))")
		}
		query, err := finderQuery("search", search, pageSize, pageToken, 1000)
		if err != nil {
			return nil, err
		}
		return a.client.Get(ctx, base+"adCampaigns", query, false)
	case "creatives":
		if groupID != "" {
			return nil, errors.New("campaign_group_id does not apply to creatives; use campaign_id")
		}
		query := []string{"q=criteria"}
		if status != "" {
			list, err := upperList(status, creativeStatus, "status")
			if err != nil {
				return nil, err
			}
			query = append(query, "intendedStatuses=List("+list+")")
		}
		if campaignID != "" {
			if !idPattern.MatchString(strings.TrimSpace(campaignID)) {
				return nil, errors.New("campaign_id must be a numeric LinkedIn ID")
			}
			query = append(query, "campaigns=List("+urn("sponsoredCampaign", strings.TrimSpace(campaignID))+")")
		}
		paging, err := pagingQuery(pageSize, pageToken, 100)
		if err != nil {
			return nil, err
		}
		query = append(query, paging...)
		query = append(query, "sortOrder=ASCENDING")
		return a.client.Get(ctx, base+"creatives", strings.Join(query, "&"), true)
	}
	return nil, errors.New("object_type must be campaign_groups, campaigns, or creatives")
}

// dateRange is an inclusive range of calendar days.
type dateRange struct{ start, end time.Time }

func (d dateRange) param() string {
	text := fmt.Sprintf("(start:(year:%d,month:%d,day:%d)", d.start.Year(), int(d.start.Month()), d.start.Day())
	return text + fmt.Sprintf(",end:(year:%d,month:%d,day:%d))", d.end.Year(), int(d.end.Month()), d.end.Day())
}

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
	if preset != "" {
		yesterday := today.AddDate(0, 0, -1)
		switch preset {
		case "last_7d", "last_14d", "last_30d", "last_90d":
			n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(preset, "last_"), "d"))
			return dateRange{yesterday.AddDate(0, 0, 1-n), yesterday}, nil
		case "this_month":
			return dateRange{time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC), today}, nil
		case "last_month":
			first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
			return dateRange{first.AddDate(0, -1, 0), first.AddDate(0, 0, -1)}, nil
		case "year_to_date":
			return dateRange{time.Date(today.Year(), 1, 1, 0, 0, 0, 0, time.UTC), today}, nil
		}
		return dateRange{}, fmt.Errorf("date_preset %q is not supported", preset)
	}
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
	if end.Before(start) {
		return dateRange{}, errors.New("until must not be before since")
	}
	if start.After(today) {
		return dateRange{}, errors.New("since is in the future")
	}
	return dateRange{start, end}, nil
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

type analyticsRequest struct {
	account, pivot, granularity string
	period                      dateRange
	campaigns, groups           []string
	metrics                     []string
}

func (a *Agent) buildAnalytics(account, pivot, granularity string, period dateRange, campaignIDs, groupIDs, metrics string) (analyticsRequest, error) {
	acct, err := accountID(account)
	if err != nil {
		return analyticsRequest{}, err
	}
	if pivot == "" {
		pivot = "CAMPAIGN"
	}
	if !pivotSet[pivot] {
		return analyticsRequest{}, fmt.Errorf("pivot %q is not supported", pivot)
	}
	if granularity == "" {
		granularity = "ALL"
	}
	if !granularities[granularity] {
		return analyticsRequest{}, errors.New("time_granularity must be ALL, DAILY, MONTHLY, or YEARLY")
	}
	campaigns, err := idList(campaignIDs, "campaign_ids")
	if err != nil {
		return analyticsRequest{}, err
	}
	groups, err := idList(groupIDs, "campaign_group_ids")
	if err != nil {
		return analyticsRequest{}, err
	}
	list := defaultMetrics
	if strings.TrimSpace(metrics) != "" {
		list = nil
		seen := map[string]bool{}
		for _, item := range strings.Split(metrics, ",") {
			item = strings.TrimSpace(item)
			if !metricPattern.MatchString(item) {
				return analyticsRequest{}, fmt.Errorf("metric %q is not a valid LinkedIn metric name", item)
			}
			if !seen[item] {
				seen[item] = true
				list = append(list, item)
			}
		}
	}
	if len(list) > maxMetrics {
		return analyticsRequest{}, fmt.Errorf("request at most %d metrics", maxMetrics)
	}
	for _, metric := range list {
		if metric == "approximateMemberReach" {
			if strings.HasPrefix(pivot, "MEMBER_") {
				return analyticsRequest{}, errors.New("approximateMemberReach is not available with member demographic pivots")
			}
			if period.days() > 92 {
				return analyticsRequest{}, errors.New("approximateMemberReach needs a date range of 92 days or fewer")
			}
		}
	}
	return analyticsRequest{account: acct, pivot: pivot, granularity: granularity, period: period, campaigns: campaigns, groups: groups, metrics: list}, nil
}

func (a *Agent) fetchAnalytics(ctx context.Context, req analyticsRequest) (map[string]any, error) {
	fields := append([]string{}, req.metrics...)
	fields = append(fields, "pivotValues")
	if req.granularity != "ALL" {
		fields = append(fields, "dateRange")
	}
	query := []string{
		"q=analytics",
		"pivot=" + req.pivot,
		"timeGranularity=" + req.granularity,
		"dateRange=" + req.period.param(),
		"accounts=List(" + urn("sponsoredAccount", req.account) + ")",
	}
	if len(req.campaigns) > 0 {
		query = append(query, "campaigns=List("+urnList("sponsoredCampaign", req.campaigns)+")")
	}
	if len(req.groups) > 0 {
		query = append(query, "campaignGroups=List("+urnList("sponsoredCampaignGroup", req.groups)+")")
	}
	query = append(query, "fields="+strings.Join(fields, ","))
	raw, err := a.client.Get(ctx, "rest/adAnalytics", strings.Join(query, "&"), false)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var body map[string]any
	if err := decoder.Decode(&body); err != nil {
		return nil, fmt.Errorf("decode LinkedIn analytics response: %w", err)
	}
	if elements, ok := body["elements"].([]any); ok {
		for _, element := range elements {
			if row, ok := element.(map[string]any); ok {
				if derived := deriveMetrics(row); len(derived) > 0 {
					row["derived"] = derived
				}
			}
		}
	}
	return body, nil
}

func (a *Agent) getAnalytics(ctx context.Context, account, pivot, granularity, preset, since, until, campaignIDs, groupIDs, metrics string) (json.RawMessage, error) {
	period, err := a.resolveRange(preset, since, until)
	if err != nil {
		return nil, err
	}
	req, err := a.buildAnalytics(account, pivot, granularity, period, campaignIDs, groupIDs, metrics)
	if err != nil {
		return nil, err
	}
	body, err := a.fetchAnalytics(ctx, req)
	if err != nil {
		return nil, err
	}
	body["request"] = map[string]any{"pivot": req.pivot, "timeGranularity": req.granularity, "dateRange": period.label(), "metrics": req.metrics}
	return json.Marshal(body)
}

func (a *Agent) comparePeriods(ctx context.Context, account, pivot, since, until, compareSince, compareUntil, campaignIDs, groupIDs, metrics string) (json.RawMessage, error) {
	if since == "" || until == "" || compareSince == "" || compareUntil == "" {
		return nil, errors.New("compare_periods needs since, until, compare_since and compare_until")
	}
	current, err := a.resolveRange("", since, until)
	if err != nil {
		return nil, err
	}
	previous, err := a.resolveRange("", compareSince, compareUntil)
	if err != nil {
		return nil, fmt.Errorf("compare period: %w", err)
	}
	reqA, err := a.buildAnalytics(account, pivot, "ALL", current, campaignIDs, groupIDs, metrics)
	if err != nil {
		return nil, err
	}
	reqB := reqA
	reqB.period = previous
	bodyA, err := a.fetchAnalytics(ctx, reqA)
	if err != nil {
		return nil, err
	}
	bodyB, err := a.fetchAnalytics(ctx, reqB)
	if err != nil {
		return nil, err
	}
	currentRows, previousRows := indexRows(bodyA), indexRows(bodyB)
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
		cur, prev := flatten(currentRows[key]), flatten(previousRows[key])
		metricChanges := map[string]any{}
		for name, c := range cur {
			entry := map[string]any{"current": c}
			if p, ok := prev[name]; ok {
				entry["previous"] = p
				entry["change"] = round(c - p)
				if p != 0 {
					entry["changePercent"] = round((c - p) / math.Abs(p) * 100)
				}
			}
			metricChanges[name] = entry
		}
		for name, p := range prev {
			if _, ok := cur[name]; !ok {
				metricChanges[name] = map[string]any{"previous": p}
			}
		}
		var pivotValues any
		if row := currentRows[key]; row != nil {
			pivotValues = row["pivotValues"]
		} else if row := previousRows[key]; row != nil {
			pivotValues = row["pivotValues"]
		}
		changes = append(changes, map[string]any{"pivotValues": pivotValues, "metrics": metricChanges})
	}
	return json.Marshal(map[string]any{
		"pivot":    reqA.pivot,
		"current":  map[string]any{"dateRange": current.label(), "elements": bodyA["elements"]},
		"previous": map[string]any{"dateRange": previous.label(), "elements": bodyB["elements"]},
		"changes":  changes,
	})
}

func indexRows(body map[string]any) map[string]map[string]any {
	rows := map[string]map[string]any{}
	elements, _ := body["elements"].([]any)
	for _, element := range elements {
		row, ok := element.(map[string]any)
		if !ok {
			continue
		}
		key, _ := json.Marshal(row["pivotValues"])
		rows[string(key)] = row
	}
	return rows
}

// flatten returns every numeric metric of a row, derived ones included.
func flatten(row map[string]any) map[string]float64 {
	result := map[string]float64{}
	for name, value := range row {
		if name == "derived" {
			if derived, ok := value.(map[string]float64); ok {
				for k, v := range derived {
					result[k] = v
				}
			}
			continue
		}
		if name == "pivotValues" || name == "dateRange" {
			continue
		}
		if number, ok := toNumber(value); ok {
			result[name] = number
		}
	}
	return result
}

func toNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		f, err := typed.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(typed, 64)
		return f, err == nil
	case float64:
		return typed, true
	}
	return 0, false
}

func round(value float64) float64 { return math.Round(value*10000) / 10000 }

// deriveMetrics computes the standard ratios from raw counters in Go so they are
// exact and consistent. A ratio is omitted when its denominator is zero or missing.
func deriveMetrics(row map[string]any) map[string]float64 {
	impressions, hasImpressions := toNumber(row["impressions"])
	clicks, hasClicks := toNumber(row["clicks"])
	cost, hasCost := toNumber(row["costInLocalCurrency"])
	if !hasCost {
		cost, hasCost = toNumber(row["costInUsd"])
	}
	conversions, hasConversions := toNumber(row["externalWebsiteConversions"])
	engagements, hasEngagements := toNumber(row["totalEngagements"])
	derived := map[string]float64{}
	if hasImpressions && impressions > 0 {
		if hasClicks {
			derived["ctrPercent"] = round(clicks / impressions * 100)
		}
		if hasCost {
			derived["cpm"] = round(cost / impressions * 1000)
		}
		if hasEngagements {
			derived["engagementRatePercent"] = round(engagements / impressions * 100)
		}
	}
	if hasCost && hasClicks && clicks > 0 {
		derived["cpc"] = round(cost / clicks)
	}
	if hasCost && hasConversions && conversions > 0 {
		derived["costPerConversion"] = round(cost / conversions)
	}
	if hasClicks && hasConversions && clicks > 0 {
		derived["conversionRatePercent"] = round(conversions / clicks * 100)
	}
	return derived
}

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

func accountID(value string) (string, error) {
	value = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(value), "urn:li:sponsoredAccount:"))
	if !idPattern.MatchString(value) {
		return "", errors.New("account_id must be a numeric LinkedIn ad account ID")
	}
	return value, nil
}

func idList(value, name string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var ids []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if !idPattern.MatchString(item) {
			return nil, fmt.Errorf("%s must be comma-separated numeric LinkedIn IDs", name)
		}
		ids = append(ids, item)
	}
	if len(ids) > 100 {
		return nil, fmt.Errorf("%s accepts at most 100 IDs", name)
	}
	return ids, nil
}

func upperList(value string, allowed map[string]bool, name string) (string, error) {
	var items []string
	for _, item := range strings.Split(value, ",") {
		item = strings.ToUpper(strings.TrimSpace(item))
		if !allowed[item] {
			return "", fmt.Errorf("%s %q is not supported", name, item)
		}
		items = append(items, item)
	}
	return strings.Join(items, ","), nil
}

// urn returns a URL-encoded LinkedIn URN such as urn%3Ali%3AsponsoredCampaign%3A123.
func urn(kind, id string) string { return "urn%3Ali%3A" + kind + "%3A" + id }

func urnList(kind string, ids []string) string {
	items := make([]string, len(ids))
	for i, id := range ids {
		items[i] = urn(kind, id)
	}
	return strings.Join(items, ",")
}

func pagingQuery(pageSize *int, pageToken string, max int) ([]string, error) {
	var query []string
	if pageSize != nil {
		if *pageSize < 1 || *pageSize > max {
			return nil, fmt.Errorf("page_size must be from 1 to %d", max)
		}
		query = append(query, "pageSize="+strconv.Itoa(*pageSize))
	}
	if pageToken != "" {
		if !tokenPattern.MatchString(pageToken) {
			return nil, errors.New("page_token must be the metadata.nextPageToken from a previous result")
		}
		query = append(query, "pageToken="+url.QueryEscape(pageToken))
	}
	return query, nil
}

// finderQuery builds a q=search request with optional search conditions.
func finderQuery(finder string, conditions []string, pageSize *int, pageToken string, max int) (string, error) {
	query := []string{"q=" + finder}
	if len(conditions) > 0 {
		query = append(query, "search=("+strings.Join(conditions, ",")+")")
	}
	paging, err := pagingQuery(pageSize, pageToken, max)
	if err != nil {
		return "", err
	}
	return strings.Join(append(query, paging...), "&"), nil
}
