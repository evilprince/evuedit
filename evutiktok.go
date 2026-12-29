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

	"evuedit/internal/evutiktok"
)

type tiktokTool struct{}

// newTikTokClient builds the TikTok client. Tests replace it to point at a local
// mock; it is a package variable, not an environment override, so nothing outside
// the process can redirect the token to another host.
var newTikTokClient = evutiktok.NewClientFromEnv

func (tiktokTool) Name() string { return "evutiktok" }
func (tiktokTool) Description() string {
	return "read-only TikTok Ads: list advertiser accounts, campaigns, ad groups, ads, performance reports by level, and period comparisons"
}

func (tiktokTool) Run(args []string, stdout, stderr io.Writer) error {
	return (tiktokTool{}).RunContext(context.Background(), args, stdout, stderr)
}

var tiktokActions = map[string]bool{
	"list_advertisers": true, "get_advertiser_info": true, "list_objects": true,
	"get_insights": true, "compare_periods": true, "list_report_options": true,
}

func (tiktokTool) RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evutiktok", flag.ContinueOnError)
	fs.SetOutput(stderr)
	action := fs.String("action", "", "list_advertisers, get_advertiser_info, list_objects, get_insights, compare_periods, or list_report_options")
	advertiserID := fs.String("advertiser-id", "", "numeric TikTok advertiser ID")
	objectType := fs.String("object-type", "", "campaigns, adgroups, or ads (list_objects)")
	status := fs.String("status", "", "campaigns only: ENABLE, DISABLE, or DELETE")
	dataLevel := fs.String("data-level", "", "AUCTION_ADVERTISER, AUCTION_CAMPAIGN (default), AUCTION_ADGROUP, or AUCTION_AD")
	granularity := fs.String("time-granularity", "", "total (default), day, hour, or lifetime")
	breakdowns := fs.String("breakdowns", "", "country_code")
	datePreset := fs.String("date-preset", "", "last_7d, last_14d, last_30d (default), last_90d, this_month, last_month, or year_to_date")
	since := fs.String("since", "", "start date YYYY-MM-DD")
	until := fs.String("until", "", "end date YYYY-MM-DD")
	compareSince := fs.String("compare-since", "", "compare_periods: previous period start YYYY-MM-DD")
	compareUntil := fs.String("compare-until", "", "compare_periods: previous period end YYYY-MM-DD")
	campaignIDs := fs.String("campaign-ids", "", "comma-separated campaign IDs to filter by")
	adgroupIDs := fs.String("adgroup-ids", "", "comma-separated ad group IDs to filter by")
	adIDs := fs.String("ad-ids", "", "comma-separated ad IDs to filter reports by")
	metrics := fs.String("metrics", "", "comma-separated metrics (default spend, impressions, clicks, ctr, cpc, cpm)")
	fields := fs.String("fields", "", "list_objects: comma-separated TikTok fields to return")
	page := fs.Int("page", 0, "page number, from 1")
	pageSize := fs.Int("page-size", 0, "page size (objects up to 100, reports up to 1000)")
	output := fs.String("output", "", "write the result to this .json file name under the output directory instead of printing it")
	outputDir := fs.String("output-dir", "", "directory for --output (default ~/evueditout; managed by the server in server jobs)")
	fs.Usage = func() { printTikTokHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	if !tiktokActions[*action] {
		return errors.New("--action must be one of list_advertisers, get_advertiser_info, list_objects, get_insights, compare_periods, list_report_options")
	}
	if *page < 0 || *pageSize < 0 {
		return errors.New("--page and --page-size must be positive")
	}

	// Fill the first configured advertiser when the request names none.
	if *action != "list_advertisers" && *action != "list_report_options" {
		*advertiserID = defaultTikTokAdvertiser(*advertiserID)
	}

	arguments := map[string]any{}
	put := func(key, value string) {
		if strings.TrimSpace(value) != "" {
			arguments[key] = strings.TrimSpace(value)
		}
	}
	putPaging := func() {
		if *page > 0 {
			arguments["page"] = *page
		}
		if *pageSize > 0 {
			arguments["page_size"] = *pageSize
		}
	}
	switch *action {
	case "get_advertiser_info":
		put("advertiser_id", *advertiserID)
	case "list_objects":
		put("advertiser_id", *advertiserID)
		put("object_type", *objectType)
		put("status", *status)
		put("campaign_ids", *campaignIDs)
		put("adgroup_ids", *adgroupIDs)
		put("fields", *fields)
		putPaging()
	case "get_insights":
		put("advertiser_id", *advertiserID)
		put("data_level", *dataLevel)
		put("metrics", *metrics)
		put("time_granularity", *granularity)
		put("breakdowns", *breakdowns)
		put("date_preset", *datePreset)
		put("since", *since)
		put("until", *until)
		put("campaign_ids", *campaignIDs)
		put("adgroup_ids", *adgroupIDs)
		put("ad_ids", *adIDs)
		putPaging()
	case "compare_periods":
		put("advertiser_id", *advertiserID)
		put("data_level", *dataLevel)
		put("metrics", *metrics)
		put("since", *since)
		put("until", *until)
		put("compare_since", *compareSince)
		put("compare_until", *compareUntil)
		put("campaign_ids", *campaignIDs)
		put("adgroup_ids", *adgroupIDs)
		put("ad_ids", *adIDs)
	}

	var outPath string
	if *output != "" {
		name := *output
		if filepath.Base(name) != name || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || !strings.HasSuffix(strings.ToLower(name), ".json") {
			return errors.New("--output must be a file name ending in .json, without directories")
		}
		dir := expandTikTokPath(*outputDir)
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

	var agent *evutiktok.Agent
	if *action == "list_report_options" {
		// Needs no token and makes no API call.
		agent = evutiktok.NewAgent(nil)
	} else {
		client, err := newTikTokClient()
		if err != nil {
			return err
		}
		agent = evutiktok.NewAgent(client)
	}
	encoded, err := json.Marshal(arguments)
	if err != nil {
		return err
	}
	data, err := agent.Call(ctx, *action, encoded)
	if err != nil {
		return err
	}
	var parsed any
	_ = json.Unmarshal(data, &parsed)
	result, err := json.MarshalIndent(map[string]any{
		"action": *action,
		"answer": tiktokAnswer(*action, parsed, tiktokPeriod(*action, *datePreset, *since, *until)),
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

// defaultTikTokAdvertiser falls back to the first ID in TIKTOK_ADVERTISER_IDS.
func defaultTikTokAdvertiser(flagValue string) string {
	if strings.TrimSpace(flagValue) != "" {
		return flagValue
	}
	first, _, _ := strings.Cut(os.Getenv("TIKTOK_ADVERTISER_IDS"), ",")
	return strings.TrimSpace(first)
}

func expandTikTokPath(path string) string {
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

// tiktokAnswer is a one-line readable summary shown as the job answer.
func tiktokAnswer(action string, parsed any, period string) string {
	object, _ := parsed.(map[string]any)
	if metrics, ok := object["metrics"].([]any); ok && action == "list_report_options" {
		return fmt.Sprintf("%d report metric(s) and %d data level(s) are supported.", len(metrics), len(asSlice(object["levels"])))
	}
	what := map[string]string{
		"list_advertisers": "advertiser accounts", "get_advertiser_info": "account details", "list_objects": "campaigns or ads",
		"get_insights": "results", "compare_periods": "results to compare",
	}[action]
	if action == "compare_periods" {
		return adsAnswer("TikTok Ads", what, period, asSlice(object["changes"]), false)
	}
	data, _ := object["data"].(map[string]any)
	rows := asSlice(data["list"])
	info, _ := data["page_info"].(map[string]any)
	total, _ := info["total_number"].(float64)
	answer := adsAnswer("TikTok Ads", what, period, rows, false)
	if int(total) > len(rows) {
		answer += fmt.Sprintf("\nThere are %d in total; ask for the next page to see more.", int(total))
	}
	return answer
}

// tiktokPeriod words the range of a report request.
func tiktokPeriod(action, preset, since, until string) string {
	if action != "get_insights" && action != "compare_periods" {
		return ""
	}
	if preset == "" && since == "" {
		preset = "last_30d"
	}
	return adsPeriod(preset, since, until)
}

func asSlice(value any) []any {
	items, _ := value.([]any)
	return items
}

func printTikTokHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evutiktok --action <action> [options]")
	fmt.Fprintln(w, "Read-only TikTok Ads. Nothing is created, changed, or deleted.")
	fmt.Fprintln(w, "Set TIKTOK_ACCESS_TOKEN first. Set TIKTOK_ADVERTISER_IDS (comma-separated) to list accounts and")
	fmt.Fprintln(w, "restrict every call to those advertisers; the app secret is never used.")
	fmt.Fprintln(w, "Actions:")
	fmt.Fprintln(w, "  list_advertisers")
	fmt.Fprintln(w, "  get_advertiser_info  --advertiser-id 7000000000001")
	fmt.Fprintln(w, "  list_objects         --advertiser-id ID --object-type campaigns [--status ENABLE] [--campaign-ids A,B]")
	fmt.Fprintln(w, "  get_insights         --advertiser-id ID [--data-level AUCTION_CAMPAIGN] [--metrics spend,clicks] [--date-preset last_30d | --since D --until D] [--time-granularity day]")
	fmt.Fprintln(w, "  compare_periods      --advertiser-id ID --since D --until D --compare-since D --compare-until D")
	fmt.Fprintln(w, "  list_report_options  (no token needed)")
	fmt.Fprintln(w, "Use --page and --page-size to page; --output result.json to save under ~/evueditout.")
}
