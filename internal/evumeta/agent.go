package evumeta

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PlatformMeta identifies the platform this agent covers.
const PlatformMeta = "meta"

// Agent is the read-only Meta Ads tool set for the evumeta agent. Every tool
// issues GET requests only; nothing here can create, change, or delete.
type Agent struct{ client *Client }

func NewAgent(client *Client) *Agent { return &Agent{client: client} }

func (a *Agent) Name() string     { return "evumeta" }
func (a *Agent) Platform() string { return PlatformMeta }

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolDefinitions returns the read-only tool registry exposed to an LLM loop.
func (a *Agent) ToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{Name: "list_ad_accounts", Description: "List the Meta ad accounts the access token can see.", Parameters: json.RawMessage(`{"type":"object","properties":{"fields":{"type":"string","description":"Comma-separated account fields"},"limit":{"type":"integer"},"after":{"type":"string","description":"Paging cursor from a previous result"}},"required":[],"additionalProperties":false}`)},
		{Name: "get_ad_account", Description: "Get details of one ad account (name, status, currency, spend, balance).", Parameters: json.RawMessage(`{"type":"object","properties":{"account_id":{"type":"string","description":"act_<digits> or digits"},"fields":{"type":"string"}},"required":["account_id"],"additionalProperties":false}`)},
		{Name: "list_objects", Description: "List campaigns, ad sets, ads, or ad creatives under an ad account (act_...) or a campaign or ad set ID.", Parameters: json.RawMessage(`{"type":"object","properties":{"parent_id":{"type":"string"},"object_type":{"type":"string","enum":["campaigns","adsets","ads","adcreatives"]},"fields":{"type":"string"},"effective_status":{"type":"string","description":"Comma-separated statuses such as ACTIVE,PAUSED"},"limit":{"type":"integer"},"after":{"type":"string"}},"required":["parent_id","object_type"],"additionalProperties":false}`)},
		{Name: "get_object", Description: "Get one campaign, ad set, ad, or ad creative by ID.", Parameters: json.RawMessage(`{"type":"object","properties":{"object_id":{"type":"string"},"fields":{"type":"string"}},"required":["object_id"],"additionalProperties":false}`)},
		{Name: "get_insights", Description: "Get performance insights (impressions, clicks, spend, reach, actions) for an account, campaign, ad set, or ad.", Parameters: json.RawMessage(`{"type":"object","properties":{"object_id":{"type":"string"},"level":{"type":"string","enum":["account","campaign","adset","ad"]},"date_preset":{"type":"string"},"since":{"type":"string","description":"YYYY-MM-DD"},"until":{"type":"string","description":"YYYY-MM-DD"},"time_increment":{"type":"string","description":"all_days, monthly, or 1-90 days"},"breakdowns":{"type":"string","description":"Comma-separated, e.g. age,gender"},"fields":{"type":"string"},"limit":{"type":"integer"},"after":{"type":"string"}},"required":["object_id"],"additionalProperties":false}`)},
		{Name: "get_activities", Description: "Get the change history of an ad account or ad set.", Parameters: json.RawMessage(`{"type":"object","properties":{"object_id":{"type":"string"},"since":{"type":"string","description":"YYYY-MM-DD"},"until":{"type":"string","description":"YYYY-MM-DD"},"limit":{"type":"integer"},"after":{"type":"string"}},"required":["object_id"],"additionalProperties":false}`)},
	}
}

var (
	accountPattern = regexp.MustCompile(`^(act_)?([0-9]{5,20})$`)
	objectPattern  = regexp.MustCompile(`^[0-9]{5,25}$`)
	fieldsPattern  = regexp.MustCompile(`^[A-Za-z0-9_.:{},]+$`)
	wordPattern    = regexp.MustCompile(`^[a-z_]+$`)
	cursorPattern  = regexp.MustCompile(`^[A-Za-z0-9_=+/\-]{1,512}$`)
	datePattern    = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

var (
	datePresets = set("today", "yesterday", "this_month", "last_month", "this_quarter", "last_quarter", "this_year", "last_year", "maximized", "data_maximum",
		"last_3d", "last_7d", "last_14d", "last_28d", "last_30d", "last_90d", "last_week_mon_sun", "last_week_sun_sat", "this_week_mon_today", "this_week_sun_today")
	levels         = set("account", "campaign", "adset", "ad")
	objectEdges    = set("campaigns", "adsets", "ads", "adcreatives")
	effectiveState = set("ACTIVE", "PAUSED", "DELETED", "ARCHIVED", "IN_PROCESS", "WITH_ISSUES", "CAMPAIGN_PAUSED", "ADSET_PAUSED", "PENDING_REVIEW", "DISAPPROVED", "PREAPPROVED", "PENDING_BILLING_INFO")
)

func set(values ...string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
}

const (
	defaultInsightMetrics = "impressions,reach,clicks,spend,cpc,cpm,ctr,frequency,actions"
	defaultActivities     = "event_time,actor_name,translated_event_type,object_name,object_type,extra_data"
	defaultAccountFields  = "name,account_id,account_status,currency,business_name,amount_spent,balance,timezone_name,created_time"
)

var defaultObjectFields = map[string]string{
	"campaigns":   "id,name,objective,status,effective_status,daily_budget,lifetime_budget,start_time,stop_time,created_time",
	"adsets":      "id,name,campaign_id,status,effective_status,optimization_goal,billing_event,daily_budget,lifetime_budget,start_time,end_time",
	"ads":         "id,name,adset_id,campaign_id,status,effective_status,created_time",
	"adcreatives": "id,name,title,body,object_type,thumbnail_url,status",
}

// Call dispatches one read-only tool call and returns the sanitized Graph JSON.
func (a *Agent) Call(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	switch name {
	case "list_ad_accounts":
		var args struct {
			Fields string `json:"fields"`
			Limit  *int   `json:"limit"`
			After  string `json:"after"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		params, err := listParams(accountFields(args.Fields), defaultAccountFields, args.Limit, args.After)
		if err != nil {
			return nil, err
		}
		return a.client.Get(ctx, "me/adaccounts", params)
	case "get_ad_account":
		var args struct {
			AccountID string `json:"account_id"`
			Fields    string `json:"fields"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		id, err := normalizeAccountID(args.AccountID)
		if err != nil {
			return nil, err
		}
		fields, err := validateFields(accountFields(args.Fields), defaultAccountFields)
		if err != nil {
			return nil, err
		}
		return a.client.Get(ctx, id, url.Values{"fields": {fields}})
	case "list_objects":
		var args struct {
			ParentID        string `json:"parent_id"`
			ObjectType      string `json:"object_type"`
			Fields          string `json:"fields"`
			EffectiveStatus string `json:"effective_status"`
			Limit           *int   `json:"limit"`
			After           string `json:"after"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		parent, err := normalizeObjectID(args.ParentID, "parent_id")
		if err != nil {
			return nil, err
		}
		if !objectEdges[args.ObjectType] {
			return nil, errors.New("object_type must be campaigns, adsets, ads, or adcreatives")
		}
		if !strings.HasPrefix(parent, "act_") && args.ObjectType == "campaigns" {
			return nil, errors.New("campaigns can only be listed under an ad account (act_...)")
		}
		params, err := listParams(args.Fields, defaultObjectFields[args.ObjectType], args.Limit, args.After)
		if err != nil {
			return nil, err
		}
		if args.EffectiveStatus != "" {
			statuses, err := splitUpper(args.EffectiveStatus)
			if err != nil {
				return nil, err
			}
			encoded, _ := json.Marshal(statuses)
			params.Set("effective_status", string(encoded))
		}
		return a.client.Get(ctx, parent+"/"+args.ObjectType, params)
	case "get_object":
		var args struct {
			ObjectID string `json:"object_id"`
			Fields   string `json:"fields"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		id, err := normalizeObjectID(args.ObjectID, "object_id")
		if err != nil {
			return nil, err
		}
		params := url.Values{}
		if args.Fields != "" {
			fields, err := validateFields(args.Fields, "")
			if err != nil {
				return nil, err
			}
			params.Set("fields", fields)
		}
		return a.client.Get(ctx, id, params)
	case "get_insights":
		var args struct {
			ObjectID      string `json:"object_id"`
			Level         string `json:"level"`
			DatePreset    string `json:"date_preset"`
			Since         string `json:"since"`
			Until         string `json:"until"`
			TimeIncrement string `json:"time_increment"`
			Breakdowns    string `json:"breakdowns"`
			Fields        string `json:"fields"`
			Limit         *int   `json:"limit"`
			After         string `json:"after"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		return a.insights(ctx, args.ObjectID, args.Level, args.DatePreset, args.Since, args.Until, args.TimeIncrement, args.Breakdowns, args.Fields, args.Limit, args.After)
	case "get_activities":
		var args struct {
			ObjectID string `json:"object_id"`
			Since    string `json:"since"`
			Until    string `json:"until"`
			Limit    *int   `json:"limit"`
			After    string `json:"after"`
		}
		if err := decodeStrict(arguments, &args); err != nil {
			return nil, err
		}
		id, err := normalizeObjectID(args.ObjectID, "object_id")
		if err != nil {
			return nil, err
		}
		params, err := listParams("", defaultActivities, args.Limit, args.After)
		if err != nil {
			return nil, err
		}
		if err := addDates(params, args.Since, args.Until, false); err != nil {
			return nil, err
		}
		return a.client.Get(ctx, id+"/activities", params)
	default:
		return nil, fmt.Errorf("unknown Meta Ads tool %q", name)
	}
}

func (a *Agent) insights(ctx context.Context, objectID, level, preset, since, until, increment, breakdowns, fields string, limit *int, after string) (json.RawMessage, error) {
	id, err := normalizeObjectID(objectID, "object_id")
	if err != nil {
		return nil, err
	}
	if level != "" && !levels[level] {
		return nil, errors.New("level must be account, campaign, adset, or ad")
	}
	if preset != "" && (since != "" || until != "") {
		return nil, errors.New("use either date_preset or since/until, not both")
	}
	if preset != "" && !datePresets[preset] {
		return nil, fmt.Errorf("date_preset %q is not supported", preset)
	}
	effectiveLevel := level
	if effectiveLevel == "" && strings.HasPrefix(id, "act_") {
		effectiveLevel = "account"
	}
	defaults := defaultInsightMetrics
	switch effectiveLevel {
	case "account":
		defaults = "account_id,account_name," + defaults
	case "campaign":
		defaults = "campaign_id,campaign_name," + defaults
	case "adset":
		defaults = "adset_id,adset_name,campaign_name," + defaults
	case "ad":
		defaults = "ad_id,ad_name,adset_name,campaign_name," + defaults
	}
	params, err := listParams(fields, defaults, limit, after)
	if err != nil {
		return nil, err
	}
	if level != "" {
		params.Set("level", level)
	}
	if since != "" || until != "" {
		if err := addDates(params, since, until, true); err != nil {
			return nil, err
		}
	} else {
		if preset == "" {
			preset = "last_30d"
		}
		params.Set("date_preset", preset)
	}
	if increment != "" {
		if increment != "all_days" && increment != "monthly" {
			days, err := strconv.Atoi(increment)
			if err != nil || days < 1 || days > 90 {
				return nil, errors.New("time_increment must be all_days, monthly, or a number of days from 1 to 90")
			}
		}
		params.Set("time_increment", increment)
	}
	if breakdowns != "" {
		for _, item := range strings.Split(breakdowns, ",") {
			if !wordPattern.MatchString(strings.TrimSpace(item)) {
				return nil, fmt.Errorf("breakdown %q is invalid", item)
			}
		}
		params.Set("breakdowns", strings.ReplaceAll(breakdowns, " ", ""))
	}
	return a.client.Get(ctx, id+"/insights", params)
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

func normalizeAccountID(value string) (string, error) {
	match := accountPattern.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return "", errors.New("account_id must be act_ followed by digits, or digits only")
	}
	return "act_" + match[2], nil
}

func normalizeObjectID(value, name string) (string, error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "act_") {
		return normalizeAccountID(value)
	}
	if !objectPattern.MatchString(value) {
		return "", fmt.Errorf("%s must be an ad account (act_<digits>) or a numeric Meta object ID", name)
	}
	return value, nil
}

// accountFields renames "status", which planners ask for, to account_status:
// ad accounts have no status field, unlike campaigns, ad sets and ads.
func accountFields(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	seen := map[string]bool{}
	var names []string
	for _, name := range strings.Split(value, ",") {
		name = strings.TrimSpace(name)
		if name == "status" {
			name = "account_status"
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return strings.Join(names, ",")
}

func validateFields(value, fallback string) (string, error) {
	value = strings.ReplaceAll(strings.TrimSpace(value), " ", "")
	if value == "" {
		return fallback, nil
	}
	if len(value) > 1000 || !fieldsPattern.MatchString(value) {
		return "", errors.New("fields must be comma-separated field names (nested like creative{id,name} is allowed) of at most 1000 characters")
	}
	depth := 0
	for _, r := range value {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				return "", errors.New("fields has unbalanced braces")
			}
		}
	}
	if depth != 0 {
		return "", errors.New("fields has unbalanced braces")
	}
	return value, nil
}

func listParams(fields, fallback string, limit *int, after string) (url.Values, error) {
	validated, err := validateFields(fields, fallback)
	if err != nil {
		return nil, err
	}
	params := url.Values{}
	if validated != "" {
		params.Set("fields", validated)
	}
	if limit != nil {
		if *limit < 1 || *limit > 500 {
			return nil, errors.New("limit must be from 1 to 500")
		}
		params.Set("limit", strconv.Itoa(*limit))
	}
	if after != "" {
		if !cursorPattern.MatchString(after) {
			return nil, errors.New("after must be a paging cursor from a previous result")
		}
		params.Set("after", after)
	}
	return params, nil
}

// addDates sets since/until. Insights take a time_range object; other edges
// take plain since and until.
func addDates(params url.Values, since, until string, asTimeRange bool) error {
	if since == "" && until == "" {
		return nil
	}
	if (since == "") != (until == "") && asTimeRange {
		return errors.New("since and until must be given together")
	}
	var start, end time.Time
	var err error
	if since != "" {
		if !datePattern.MatchString(since) {
			return errors.New("since must be YYYY-MM-DD")
		}
		if start, err = time.Parse("2006-01-02", since); err != nil {
			return errors.New("since is not a valid date")
		}
	}
	if until != "" {
		if !datePattern.MatchString(until) {
			return errors.New("until must be YYYY-MM-DD")
		}
		if end, err = time.Parse("2006-01-02", until); err != nil {
			return errors.New("until is not a valid date")
		}
	}
	if since != "" && until != "" && end.Before(start) {
		return errors.New("until must not be before since")
	}
	if asTimeRange {
		encoded, _ := json.Marshal(map[string]string{"since": since, "until": until})
		params.Set("time_range", string(encoded))
		return nil
	}
	if since != "" {
		params.Set("since", since)
	}
	if until != "" {
		params.Set("until", until)
	}
	return nil
}

func splitUpper(value string) ([]string, error) {
	var result []string
	for _, item := range strings.Split(value, ",") {
		item = strings.ToUpper(strings.TrimSpace(item))
		if !effectiveState[item] {
			return nil, fmt.Errorf("effective_status %q is not supported", item)
		}
		result = append(result, item)
	}
	return result, nil
}
