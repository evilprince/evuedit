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

	"evuedit/internal/evumeta"
)

type metaTool struct{}

// newMetaClient builds the Graph client. Tests replace it to point at a local mock;
// it is a package variable, not an environment override, so nothing outside the
// process can redirect the token to another host.
var newMetaClient = evumeta.NewClientFromEnv

func (metaTool) Name() string { return "evumeta" }
func (metaTool) Description() string {
	return "read-only Meta (Facebook and Instagram) Ads: list ad accounts, campaigns, ad sets, ads, creatives, insights, and change history"
}

func (metaTool) Run(args []string, stdout, stderr io.Writer) error {
	return (metaTool{}).RunContext(context.Background(), args, stdout, stderr)
}

var metaActions = map[string]bool{
	"list_ad_accounts": true, "get_ad_account": true, "list_objects": true,
	"get_object": true, "get_insights": true, "get_activities": true,
}

func (metaTool) RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evumeta", flag.ContinueOnError)
	fs.SetOutput(stderr)
	action := fs.String("action", "", "list_ad_accounts, get_ad_account, list_objects, get_object, get_insights, or get_activities")
	accountID := fs.String("account-id", "", "ad account ID (act_<digits> or digits) for get_ad_account")
	objectID := fs.String("object-id", "", "ad account (act_...), campaign, ad set, ad, or creative ID")
	parentID := fs.String("parent-id", "", "ad account (act_...), campaign, or ad set ID whose children list_objects returns")
	objectType := fs.String("object-type", "", "campaigns, adsets, ads, or adcreatives (list_objects)")
	fields := fs.String("fields", "", "comma-separated fields (defaults depend on the action)")
	level := fs.String("level", "", "insights level: account, campaign, adset, or ad")
	datePreset := fs.String("date-preset", "", "insights date preset such as last_7d or last_30d (default last_30d)")
	since := fs.String("since", "", "start date YYYY-MM-DD")
	until := fs.String("until", "", "end date YYYY-MM-DD")
	timeIncrement := fs.String("time-increment", "", "insights time increment: all_days, monthly, or 1-90 days")
	breakdowns := fs.String("breakdowns", "", "comma-separated insights breakdowns such as age,gender")
	effectiveStatus := fs.String("effective-status", "", "comma-separated statuses to keep, such as ACTIVE,PAUSED (list_objects)")
	limit := fs.Int("limit", 0, "page size, 1-500 (default: Meta's default)")
	after := fs.String("after", "", "paging cursor from a previous result (paging.cursors.after)")
	output := fs.String("output", "", "write the result to this .json file name under the output directory instead of printing it")
	outputDir := fs.String("output-dir", "", "directory for --output (default ~/evueditout; managed by the server in server jobs)")
	fs.Usage = func() { printMetaHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	if !metaActions[*action] {
		return errors.New("--action must be one of list_ad_accounts, get_ad_account, list_objects, get_object, get_insights, get_activities")
	}
	if *limit < 0 {
		return errors.New("--limit must be positive")
	}

	// A job that carries a user's account uses only that token and account.
	user, _ := ctx.Value(metaAdsCredentialsKey{}).(*metaAdsCredentials)
	defaultAccount := defaultMetaAccount
	if user != nil {
		defaultAccount = func(named string) string {
			if strings.TrimSpace(named) != "" {
				return named
			}
			return user.AccountID
		}
	}

	// Fill the configured account when the request names none.
	switch *action {
	case "get_ad_account":
		*accountID = defaultAccount(*accountID)
	case "list_objects":
		*parentID = defaultAccount(*parentID)
	case "get_insights", "get_activities":
		*objectID = defaultAccount(*objectID)
	}

	arguments := map[string]any{}
	put := func(key, value string) {
		if strings.TrimSpace(value) != "" {
			arguments[key] = strings.TrimSpace(value)
		}
	}
	if *limit > 0 {
		arguments["limit"] = *limit
	}
	switch *action {
	case "list_ad_accounts":
		put("fields", *fields)
		put("after", *after)
	case "get_ad_account":
		put("account_id", *accountID)
		put("fields", *fields)
	case "list_objects":
		put("parent_id", *parentID)
		put("object_type", *objectType)
		put("fields", *fields)
		put("effective_status", *effectiveStatus)
		put("after", *after)
	case "get_object":
		put("object_id", *objectID)
		put("fields", *fields)
	case "get_insights":
		put("object_id", *objectID)
		put("level", *level)
		put("date_preset", *datePreset)
		put("since", *since)
		put("until", *until)
		put("time_increment", *timeIncrement)
		put("breakdowns", *breakdowns)
		put("fields", *fields)
		put("after", *after)
	case "get_activities":
		put("object_id", *objectID)
		put("since", *since)
		put("until", *until)
		put("after", *after)
	}

	var outPath string
	if *output != "" {
		name := *output
		if filepath.Base(name) != name || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || !strings.HasSuffix(strings.ToLower(name), ".json") {
			return errors.New("--output must be a file name ending in .json, without directories")
		}
		dir := expandMetaPath(*outputDir)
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

	var client *evumeta.Client
	var err error
	if user != nil {
		client = newUserMetaClient(user.AccessToken)
	} else if client, err = newMetaClient(); err != nil {
		return err
	}
	encoded, err := json.Marshal(arguments)
	if err != nil {
		return err
	}
	data, err := evumeta.NewAgent(client).Call(ctx, *action, encoded)
	if err != nil {
		return err
	}
	var parsed any
	_ = json.Unmarshal(data, &parsed)
	result, err := json.MarshalIndent(map[string]any{
		"action": *action,
		"answer": metaAnswer(*action, parsed, metaPeriod(*action, *datePreset, *since, *until)),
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

// defaultMetaAccount falls back to META_AD_ACCOUNT_ID, given as act_<digits> or
// digits. The result always has the act_ prefix that marks an ad account.
func defaultMetaAccount(flagValue string) string {
	if strings.TrimSpace(flagValue) != "" {
		return flagValue
	}
	id := strings.TrimSpace(os.Getenv("META_AD_ACCOUNT_ID"))
	if id == "" {
		return ""
	}
	return "act_" + strings.TrimPrefix(id, "act_")
}

func expandMetaPath(path string) string {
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

// metaAnswer is a one-line readable summary shown as the job answer.
func metaAnswer(action string, parsed any, period string) string {
	object, _ := parsed.(map[string]any)
	what := map[string]string{
		"list_ad_accounts": "ad accounts", "get_ad_account": "account details", "list_objects": "campaigns or ads",
		"get_object": "details", "get_insights": "results", "get_activities": "changes",
	}[action]
	rows, isList := object["data"].([]any)
	if !isList && object != nil {
		rows = []any{object}
	}
	paging, _ := object["paging"].(map[string]any)
	return adsAnswer("Meta Ads", what, period, rows, paging != nil && paging["hasNextPage"] == true)
}

// metaPeriod words the range of an insights or activity request.
func metaPeriod(action, preset, since, until string) string {
	if action == "get_insights" && preset == "" && since == "" {
		preset = "last_30d"
	}
	if action != "get_insights" && action != "get_activities" {
		return ""
	}
	return adsPeriod(preset, since, until)
}

func printMetaHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evumeta --action <action> [options]")
	fmt.Fprintln(w, "Read-only Meta (Facebook and Instagram) Ads. Nothing is created, changed, or deleted.")
	fmt.Fprintln(w, "Set META_ACCESS_TOKEN (ads_read) first; optional META_AD_ACCOUNT_ID (default account), META_APP_SECRET and META_API_VERSION.")
	fmt.Fprintln(w, "Actions:")
	fmt.Fprintln(w, "  list_ad_accounts")
	fmt.Fprintln(w, "  get_ad_account   --account-id act_123456789")
	fmt.Fprintln(w, "  list_objects     --parent-id act_123456789 --object-type campaigns [--effective-status ACTIVE]")
	fmt.Fprintln(w, "  get_object       --object-id <id> [--fields name,status]")
	fmt.Fprintln(w, "  get_insights     --object-id <id> [--level campaign] [--date-preset last_7d | --since D --until D] [--breakdowns age,gender]")
	fmt.Fprintln(w, "  get_activities   --object-id act_123456789 [--since D --until D]")
	fmt.Fprintln(w, "Use --limit and --after to page; --output result.json to save under ~/evueditout.")
}
