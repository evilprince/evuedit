package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"evuedit/internal/evulinkedin"
)

type linkedinTool struct{}

// newLinkedInClient builds the LinkedIn client. Tests replace it to point at a
// local mock; it is a package variable, not an environment override, so nothing
// outside the process can redirect the token to another host.
var newLinkedInClient = evulinkedin.NewClientFromEnv

func (linkedinTool) Name() string { return "evulinkedin" }
func (linkedinTool) Description() string {
	return "read-only LinkedIn Ads: list ad accounts, campaign groups, campaigns, creatives, performance analytics by pivot, and period comparisons"
}

func (linkedinTool) Run(args []string, stdout, stderr io.Writer) error {
	return (linkedinTool{}).RunContext(context.Background(), args, stdout, stderr)
}

var linkedinActions = map[string]bool{
	"list_ad_accounts": true, "get_ad_account": true, "list_objects": true,
	"get_object": true, "get_analytics": true, "compare_periods": true,
}

func (linkedinTool) RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evulinkedin", flag.ContinueOnError)
	fs.SetOutput(stderr)
	action := fs.String("action", "", "list_ad_accounts, get_ad_account, list_objects, get_object, get_analytics, or compare_periods")
	accountID := fs.String("account-id", "", "numeric LinkedIn ad account ID")
	objectType := fs.String("object-type", "", "campaign_groups, campaigns, or creatives (list_objects, get_object)")
	objectID := fs.String("object-id", "", "numeric campaign group, campaign, or creative ID (get_object)")
	accountType := fs.String("account-type", "", "list_ad_accounts filter: BUSINESS or ENTERPRISE")
	status := fs.String("status", "", "comma-separated statuses to keep, such as ACTIVE,PAUSED")
	campaignGroupID := fs.String("campaign-group-id", "", "only campaigns in this campaign group (list_objects)")
	campaignID := fs.String("campaign-id", "", "only creatives of this campaign (list_objects)")
	pivot := fs.String("pivot", "", "analytics pivot such as CAMPAIGN (default), CREATIVE, ACCOUNT, MEMBER_JOB_FUNCTION")
	granularity := fs.String("time-granularity", "", "ALL (default), DAILY, MONTHLY, or YEARLY")
	datePreset := fs.String("date-preset", "", "last_7d, last_14d, last_30d (default), last_90d, this_month, last_month, or year_to_date")
	since := fs.String("since", "", "start date YYYY-MM-DD")
	until := fs.String("until", "", "end date YYYY-MM-DD")
	compareSince := fs.String("compare-since", "", "compare_periods: previous period start YYYY-MM-DD")
	compareUntil := fs.String("compare-until", "", "compare_periods: previous period end YYYY-MM-DD")
	campaignIDs := fs.String("campaign-ids", "", "comma-separated campaign IDs to filter analytics")
	campaignGroupIDs := fs.String("campaign-group-ids", "", "comma-separated campaign group IDs to filter analytics")
	metrics := fs.String("metrics", "", "comma-separated LinkedIn metrics (default impressions, clicks, cost, conversions)")
	pageSize := fs.Int("page-size", 0, "page size (default: LinkedIn's default)")
	pageToken := fs.String("page-token", "", "metadata.nextPageToken from a previous result")
	output := fs.String("output", "", "write the result to this .json file name under the output directory instead of printing it")
	outputDir := fs.String("output-dir", "", "directory for --output (default ~/evueditout; managed by the server in server jobs)")
	fs.Usage = func() { printLinkedInHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	if !linkedinActions[*action] {
		return errors.New("--action must be one of list_ad_accounts, get_ad_account, list_objects, get_object, get_analytics, compare_periods")
	}
	if *pageSize < 0 {
		return errors.New("--page-size must be positive")
	}

	// Fill the configured account when the request names none.
	if *action != "list_ad_accounts" {
		*accountID = defaultLinkedInAccount(*accountID)
	}

	arguments := map[string]any{}
	put := func(key, value string) {
		if strings.TrimSpace(value) != "" {
			arguments[key] = strings.TrimSpace(value)
		}
	}
	if *pageSize > 0 {
		arguments["page_size"] = *pageSize
	}
	switch *action {
	case "list_ad_accounts":
		put("status", *status)
		put("type", *accountType)
		put("page_token", *pageToken)
	case "get_ad_account":
		put("account_id", *accountID)
	case "list_objects":
		put("account_id", *accountID)
		put("object_type", *objectType)
		put("status", *status)
		put("campaign_group_id", *campaignGroupID)
		put("campaign_id", *campaignID)
		put("page_token", *pageToken)
	case "get_object":
		put("account_id", *accountID)
		put("object_type", *objectType)
		put("object_id", *objectID)
	case "get_analytics":
		put("account_id", *accountID)
		put("pivot", *pivot)
		put("time_granularity", *granularity)
		put("date_preset", *datePreset)
		put("since", *since)
		put("until", *until)
		put("campaign_ids", *campaignIDs)
		put("campaign_group_ids", *campaignGroupIDs)
		put("metrics", *metrics)
	case "compare_periods":
		put("account_id", *accountID)
		put("pivot", *pivot)
		put("since", *since)
		put("until", *until)
		put("compare_since", *compareSince)
		put("compare_until", *compareUntil)
		put("campaign_ids", *campaignIDs)
		put("campaign_group_ids", *campaignGroupIDs)
		put("metrics", *metrics)
	}

	var outPath string
	if *output != "" {
		name := *output
		if filepath.Base(name) != name || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || !strings.HasSuffix(strings.ToLower(name), ".json") {
			return errors.New("--output must be a file name ending in .json, without directories")
		}
		dir := expandLinkedInPath(*outputDir)
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			dir = filepath.Join(home, "evueditout")
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("create output directory: %w", err)
		}
		outPath = filepath.Join(dir, name)
		if _, err := os.Lstat(outPath); err == nil {
			return fmt.Errorf("output %q already exists; choose another name or move it", name)
		}
	}

	client, err := newLinkedInClient()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(arguments)
	if err != nil {
		return err
	}
	data, err := evulinkedin.NewAgent(client).Call(ctx, *action, encoded)
	if err != nil {
		return err
	}
	var parsed any
	_ = json.Unmarshal(data, &parsed)
	result, err := json.MarshalIndent(map[string]any{
		"action": *action,
		"answer": linkedinAnswer(*action, parsed, linkedinPeriod(*action, *datePreset, *since, *until)),
		"data":   parsed,
	}, "", "  ")
	if err != nil {
		return err
	}
	result = append(result, '\n')
	if outPath == "" {
		_, err = stdout.Write(result)
		return err
	}
	file, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return fmt.Errorf("save result: %w", err)
	}
	if _, err := file.Write(result); err != nil {
		file.Close()
		os.Remove(outPath)
		return fmt.Errorf("save result: %w", err)
	}
	if err := file.Close(); err != nil {
		os.Remove(outPath)
		return fmt.Errorf("save result: %w", err)
	}
	fmt.Fprintf(stdout, "Created %s\n", outPath)
	return nil
}

// defaultLinkedInAccount falls back to LINKEDIN_AD_ACCOUNT_ID.
func defaultLinkedInAccount(flagValue string) string {
	if strings.TrimSpace(flagValue) != "" {
		return flagValue
	}
	return strings.TrimSpace(os.Getenv("LINKEDIN_AD_ACCOUNT_ID"))
}

func expandLinkedInPath(path string) string {
	path = strings.TrimSpace(path)
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~"))
}

// linkedinAnswer is a one-line readable summary shown as the job answer.
func linkedinAnswer(action string, parsed any, period string) string {
	object, _ := parsed.(map[string]any)
	what := map[string]string{
		"list_ad_accounts": "ad accounts", "get_ad_account": "account details", "list_objects": "campaigns or ads",
		"get_object": "details", "get_analytics": "results", "compare_periods": "results to compare",
	}[action]
	rows, isList := object["elements"].([]any)
	if action == "compare_periods" {
		rows, isList = object["changes"].([]any)
	}
	if !isList && object != nil {
		rows = []any{object}
	}
	metadata, _ := object["metadata"].(map[string]any)
	token, _ := metadata["nextPageToken"].(string)
	return adsAnswer("LinkedIn Ads", what, period, rows, token != "")
}

// linkedinPeriod words the range of an analytics request.
func linkedinPeriod(action, preset, since, until string) string {
	if action != "get_analytics" && action != "compare_periods" {
		return ""
	}
	if preset == "" && since == "" {
		preset = "last_30d"
	}
	return adsPeriod(preset, since, until)
}

func printLinkedInHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evulinkedin --action <action> [options]")
	fmt.Fprintln(w, "Read-only LinkedIn Ads. Nothing is created, changed, or deleted.")
	fmt.Fprintln(w, "Set LINKEDIN_ACCESS_TOKEN (r_ads, r_ads_reporting) first; optional LINKEDIN_AD_ACCOUNT_ID (default account), LINKEDIN_API_VERSION, and")
	fmt.Fprintln(w, "LINKEDIN_CLIENT_ID + LINKEDIN_CLIENT_SECRET + LINKEDIN_REFRESH_TOKEN to refresh an expired token.")
	fmt.Fprintln(w, "Actions:")
	fmt.Fprintln(w, "  list_ad_accounts [--status ACTIVE] [--account-type BUSINESS]")
	fmt.Fprintln(w, "  get_ad_account   --account-id 123456789")
	fmt.Fprintln(w, "  list_objects     --account-id 123456789 --object-type campaigns [--status ACTIVE] [--campaign-group-id N]")
	fmt.Fprintln(w, "  get_object       --account-id 123456789 --object-type creatives --object-id N")
	fmt.Fprintln(w, "  get_analytics    --account-id 123456789 [--pivot CAMPAIGN] [--date-preset last_30d | --since D --until D] [--time-granularity DAILY]")
	fmt.Fprintln(w, "  compare_periods  --account-id 123456789 --since D --until D --compare-since D --compare-until D")
	fmt.Fprintln(w, "Use --page-size and --page-token to page; --output result.json to save under ~/evueditout.")
}
