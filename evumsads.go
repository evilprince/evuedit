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

	"evuedit/internal/evumsads"
)

type msadsTool struct{}

// newMsadsClient builds the TikTok client. Tests replace it to point at a local
// mock; it is a package variable, not an environment override, so nothing outside
// the process can redirect the token to another host.
var newMsadsClient = evumsads.NewClientFromEnv

func (msadsTool) Name() string { return "evumsads" }
func (msadsTool) Description() string {
	return "read-only Microsoft Advertising (Bing Ads): list accounts, campaigns, ad groups, ads, performance reports (campaign, ad group, keyword), and period comparisons"
}

func (msadsTool) Run(args []string, stdout, stderr io.Writer) error {
	return (msadsTool{}).RunContext(context.Background(), args, stdout, stderr)
}

var msadsActions = map[string]bool{
	"list_accounts": true, "list_objects": true, "get_report": true,
	"compare_periods": true, "list_report_options": true,
}

func (msadsTool) RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evumsads", flag.ContinueOnError)
	fs.SetOutput(stderr)
	action := fs.String("action", "", "list_accounts, list_objects, get_report, compare_periods, or list_report_options")
	accountID := fs.String("account-id", "", "numeric Microsoft Advertising account ID")
	objectType := fs.String("object-type", "", "campaigns, adgroups, or ads (list_objects)")
	campaignID := fs.String("campaign-id", "", "list_objects adgroups: the campaign ID")
	adgroupID := fs.String("adgroup-id", "", "list_objects ads: the ad group ID")
	campaignType := fs.String("campaign-type", "", "list_objects campaigns: space-separated types (default Search)")
	reportType := fs.String("report-type", "", "campaign, adgroup, or keyword")
	columns := fs.String("columns", "", "comma-separated report columns (see list_report_options)")
	aggregation := fs.String("aggregation", "", "summary (default), daily, weekly, or monthly")
	datePreset := fs.String("date-preset", "", "last_7d, last_14d, last_30d (default), last_90d, this_month, last_month, or year_to_date")
	since := fs.String("since", "", "start date YYYY-MM-DD")
	until := fs.String("until", "", "end date YYYY-MM-DD")
	compareSince := fs.String("compare-since", "", "compare_periods: previous period start YYYY-MM-DD")
	compareUntil := fs.String("compare-until", "", "compare_periods: previous period end YYYY-MM-DD")
	campaignIDs := fs.String("campaign-ids", "", "comma-separated campaign IDs to limit a report to")
	maxRows := fs.Int("max-rows", 0, "get_report: maximum rows to return (up to 5000)")
	output := fs.String("output", "", "write the result to this .json file name under the output directory instead of printing it")
	outputDir := fs.String("output-dir", "", "directory for --output (default ~/evueditout; managed by the server in server jobs)")
	fs.Usage = func() { printMsadsHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	if !msadsActions[*action] {
		return errors.New("--action must be one of list_accounts, list_objects, get_report, compare_periods, list_report_options")
	}
	if *maxRows < 0 {
		return errors.New("--max-rows must be positive")
	}

	// Fill the first configured account, and the campaign level for reports,
	// when the request names none.
	if *action != "list_accounts" && *action != "list_report_options" {
		*accountID = defaultMsadsAccount(*accountID)
	}
	if (*action == "get_report" || *action == "compare_periods") && strings.TrimSpace(*reportType) == "" {
		*reportType = "campaign"
	}

	arguments := map[string]any{}
	put := func(key, value string) {
		if strings.TrimSpace(value) != "" {
			arguments[key] = strings.TrimSpace(value)
		}
	}
	switch *action {
	case "list_objects":
		put("account_id", *accountID)
		put("object_type", *objectType)
		put("campaign_id", *campaignID)
		put("adgroup_id", *adgroupID)
		put("campaign_type", *campaignType)
	case "get_report":
		put("account_id", *accountID)
		put("report_type", *reportType)
		put("columns", *columns)
		put("aggregation", *aggregation)
		put("date_preset", *datePreset)
		put("since", *since)
		put("until", *until)
		put("campaign_ids", *campaignIDs)
		if *maxRows > 0 {
			arguments["max_rows"] = *maxRows
		}
	case "compare_periods":
		put("account_id", *accountID)
		put("report_type", *reportType)
		put("columns", *columns)
		put("since", *since)
		put("until", *until)
		put("compare_since", *compareSince)
		put("compare_until", *compareUntil)
		put("campaign_ids", *campaignIDs)
	}

	var outPath string
	if *output != "" {
		name := *output
		if filepath.Base(name) != name || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || !strings.HasSuffix(strings.ToLower(name), ".json") {
			return errors.New("--output must be a file name ending in .json, without directories")
		}
		dir := expandMsadsPath(*outputDir)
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

	var agent *evumsads.Agent
	if *action == "list_report_options" {
		// Needs no token and makes no API call.
		agent = evumsads.NewAgent(nil)
	} else {
		client, err := newMsadsClient()
		if err != nil {
			return err
		}
		agent = evumsads.NewAgent(client)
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
		"answer": msadsAnswer(*action, parsed, msadsPeriod(*action, *datePreset, *since, *until)),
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

// defaultMsadsAccount falls back to the first ID in MSADS_ACCOUNT_IDS.
func defaultMsadsAccount(flagValue string) string {
	if strings.TrimSpace(flagValue) != "" {
		return flagValue
	}
	first, _, _ := strings.Cut(os.Getenv("MSADS_ACCOUNT_IDS"), ",")
	return strings.TrimSpace(first)
}

func expandMsadsPath(path string) string {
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

// msadsAnswer is a one-line readable summary shown as the job answer.
func msadsAnswer(action string, parsed any, period string) string {
	object, _ := parsed.(map[string]any)
	data, _ := object["data"].(map[string]any)
	switch action {
	case "list_report_options":
		return fmt.Sprintf("%d report type(s) are supported.", len(msadsSlice(object["reportTypes"])))
	case "compare_periods":
		return adsAnswer("Microsoft Ads", "results to compare", period, msadsSlice(object["changes"]), false)
	case "get_report":
		truncated, _ := object["truncated"].(bool)
		return adsAnswer("Microsoft Ads", "results", period, msadsSlice(object["rows"]), truncated)
	case "list_objects":
		for _, key := range []string{"Campaigns", "AdGroups", "Ads"} {
			if rows, ok := data[key].([]any); ok {
				return adsAnswer("Microsoft Ads", "campaigns or ads", "", rows, false)
			}
		}
	}
	return adsAnswer("Microsoft Ads", "accounts", "", msadsSlice(data["Accounts"]), false)
}

// msadsPeriod words the range of a report request.
func msadsPeriod(action, preset, since, until string) string {
	if action != "get_report" && action != "compare_periods" {
		return ""
	}
	if preset == "" && since == "" {
		preset = "last_30d"
	}
	return adsPeriod(preset, since, until)
}

func msadsSlice(value any) []any {
	items, _ := value.([]any)
	return items
}

func printMsadsHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evumsads --action <action> [options]")
	fmt.Fprintln(w, "Read-only Microsoft Advertising. Nothing is created, changed, or deleted.")
	fmt.Fprintln(w, "Set MSADS_ACCESS_TOKEN and MSADS_DEVELOPER_TOKEN first, plus MSADS_CUSTOMER_ID for campaigns and reports.")
	fmt.Fprintln(w, "Optional: MSADS_ACCOUNT_IDS (allow-list), MSADS_SANDBOX=true, and MSADS_CLIENT_ID + MSADS_REFRESH_TOKEN to refresh the token.")
	fmt.Fprintln(w, "Actions:")
	fmt.Fprintln(w, "  list_accounts")
	fmt.Fprintln(w, "  list_objects         --account-id N --object-type campaigns | adgroups --campaign-id N | ads --adgroup-id N")
	fmt.Fprintln(w, "  get_report           --account-id N --report-type campaign [--columns A,B] [--aggregation daily] [--date-preset last_30d | --since D --until D]")
	fmt.Fprintln(w, "  compare_periods      --account-id N --report-type campaign --since D --until D --compare-since D --compare-until D")
	fmt.Fprintln(w, "  list_report_options  (no token needed)")
	fmt.Fprintln(w, "Reports are built by Microsoft and can take a few minutes. --output result.json saves under ~/evueditout.")
}
