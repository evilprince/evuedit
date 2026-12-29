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

	"evuedit/internal/evuanalytics"
)

type analyticsTool struct{}

// newAnalyticsClient builds the API client. Tests replace it to point at a local
// mock; it is a package variable, not an environment override, so nothing outside
// the process can redirect the token to another host.
var newAnalyticsClient = evuanalytics.NewClientFromEnv

func (analyticsTool) Name() string { return "evuanalytics" }
func (analyticsTool) Description() string {
	return "read-only Google Analytics 4: list properties, run reports and realtime reports, and list available fields"
}

func (analyticsTool) Run(args []string, stdout, stderr io.Writer) error {
	return (analyticsTool{}).RunContext(context.Background(), args, stdout, stderr)
}

func (analyticsTool) RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evuanalytics", flag.ContinueOnError)
	fs.SetOutput(stderr)
	action := fs.String("action", "", "list_properties, run_report, run_realtime_report, or list_fields")
	propertyID := fs.String("property-id", "", "numeric GA4 property ID (default GOOGLE_ANALYTICS_PROPERTY_ID)")
	metrics := fs.String("metrics", "", "comma-separated metrics, such as activeUsers,sessions")
	dimensions := fs.String("dimensions", "", "comma-separated dimensions, such as date,country,pagePath")
	startDate := fs.String("start-date", "", "YYYY-MM-DD, today, yesterday, or NdaysAgo (default 28daysAgo)")
	endDate := fs.String("end-date", "", "YYYY-MM-DD, today, yesterday, or NdaysAgo (default yesterday)")
	orderBy := fs.String("order-by", "", "a requested metric or dimension; prefix - for descending")
	limit := fs.Int("limit", 0, "maximum rows, 1-10000 (default 100)")
	offset := fs.Int("offset", 0, "rows to skip (run_report)")
	output := fs.String("output", "", "write the result to this .json file name under the output directory instead of printing it")
	outputDir := fs.String("output-dir", "", "directory for --output (default ~/evueditout; managed by the server in server jobs)")
	fs.Usage = func() { printAnalyticsHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	switch *action {
	case "list_properties", "run_report", "run_realtime_report", "list_fields":
	default:
		return errors.New("--action must be one of list_properties, run_report, run_realtime_report, list_fields")
	}

	var outPath string
	if name := *output; name != "" {
		if filepath.Base(name) != name || strings.ContainsAny(name, `/\`) || !strings.HasSuffix(strings.ToLower(name), ".json") {
			return errors.New("--output must be a file name ending in .json, without directories")
		}
		dir := strings.TrimSpace(*outputDir)
		if dir == "" || dir == "~" || strings.HasPrefix(dir, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			if dir == "" {
				dir = filepath.Join(home, "evueditout")
			} else {
				dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
			}
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("create output directory: %w", err)
		}
		outPath = filepath.Join(dir, name)
		if _, err := os.Lstat(outPath); err == nil {
			return fmt.Errorf("output %q already exists; choose another name or move it", name)
		}
	}

	var client *evuanalytics.Client
	property := *propertyID
	// A job that carries a user's account uses only that account and its property.
	if user, _ := ctx.Value(googleAnalyticsCredentialsKey{}).(*googleAnalyticsCredentials); user != nil {
		client, property = newUserAnalyticsClient(user.AccessToken), user.PropertyID
	} else {
		var err error
		if client, err = newAnalyticsClient(ctx); err != nil {
			return err
		}
		if strings.TrimSpace(property) == "" {
			property = os.Getenv("GOOGLE_ANALYTICS_PROPERTY_ID")
		}
	}
	request := evuanalytics.Request{PropertyID: property, Metrics: *metrics, Dimensions: *dimensions, StartDate: *startDate, EndDate: *endDate, OrderBy: *orderBy, Limit: *limit, Offset: *offset}

	var data any
	var answer string
	var err error
	switch *action {
	case "list_properties":
		properties, listErr := client.ListProperties(ctx)
		data, answer, err = properties, analyticsPropertiesAnswer(properties), listErr
	case "list_fields":
		fields, listErr := client.ListFields(ctx, property)
		data, answer, err = fields, fmt.Sprintf("Returned %d metrics and %d dimensions.", len(fields.Metrics), len(fields.Dimensions)), listErr
	default:
		run := client.RunReport
		if *action == "run_realtime_report" {
			run = client.RunRealtimeReport
		}
		report, runErr := run(ctx, request)
		data, answer, err = report, analyticsReportAnswer(report, *action == "run_realtime_report"), runErr
	}
	if err != nil {
		return err
	}
	result, err := json.MarshalIndent(map[string]any{"action": *action, "answer": answer, "data": data}, "", "  ")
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
	_, err = file.Write(result)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(outPath)
		return fmt.Errorf("save result: %w", err)
	}
	fmt.Fprintf(stdout, "Created %s\n", outPath)
	return nil
}

func printAnalyticsHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evuanalytics --action <action> [options]")
	fmt.Fprintln(w, "Read-only Google Analytics 4. Nothing is created, changed, or deleted.")
	fmt.Fprintln(w, "Set GOOGLE_ANALYTICS_CLIENT_ID, _CLIENT_SECRET and _REFRESH_TOKEN (scope analytics.readonly); optional GOOGLE_ANALYTICS_PROPERTY_ID (default property).")
	fmt.Fprintln(w, "Actions:")
	fmt.Fprintln(w, "  list_properties")
	fmt.Fprintln(w, "  run_report           [--property-id N] [--metrics activeUsers] [--dimensions pagePath] [--start-date 7daysAgo] [--end-date yesterday] [--order-by -activeUsers]")
	fmt.Fprintln(w, "  run_realtime_report  [--property-id N] [--dimensions country]")
	fmt.Fprintln(w, "  list_fields          [--property-id N]")
}
