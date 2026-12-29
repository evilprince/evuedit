package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"evuedit/internal/evumarketing"
)

type marketingTool struct{}

func (marketingTool) Name() string { return "evumarketing" }
func (marketingTool) Description() string {
	return "access Google Ads accounts, query metrics, validate assets, upload on explicit request, and reject pending local assets"
}
func (marketingTool) Run(args []string, stdout, stderr io.Writer) error {
	return (marketingTool{}).RunContext(context.Background(), args, stdout, stderr)
}

func (marketingTool) RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evumarketing", flag.ContinueOnError)
	fs.SetOutput(stderr)
	platform := fs.String("platform", "", "marketing platform (google)")
	action := fs.String("action", "", "Google Ads action, including upload_prepared_assets and reject_prepared_assets for evuai sessions")
	customerID := fs.String("customer-id", "", "Google Ads customer ID (ten digits; hyphens optional)")
	gaql := fs.String("gaql", "", "read-only Google Ads Query Language SELECT query")
	operationsJSON := fs.String("operations", "", "JSON array of Google Ads asset mutation operations")
	adtype := fs.String("adtype", "", "campaign image preset: performance_max, demand_gen, responsive_display, search_image_assets, or fixed_display")
	inputFile := fs.String("file", "", "source image to render and upload")
	logoFile := fs.String("logo", "", "optional logo image to render and upload")
	fit := fs.String("fit", "pad", "image fit mode: pad or crop")
	padding := fs.String("padding", "blur", "padding mode: blur, auto, or #RRGGBB")
	outputDir := fs.String("output-dir", "", "generated image output directory (default ~/evueditout)")
	sessionName := fs.String("session", "", "evuai session containing a pending local Google Ads asset batch")
	fs.Usage = func() { printMarketingHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *platform != "google" {
		return errors.New("--platform google is required")
	}
	if *action != "list_accessible_customers" && *action != "query_ads_metrics" && *action != "create_asset_or_mutate" && *action != "generate_and_upload_assets" && *action != "upload_prepared_assets" && *action != "reject_prepared_assets" {
		return errors.New("unsupported --action")
	}
	var session *plannerSession
	var err error
	if *sessionName != "" {
		session, err = loadPlannerSession(*sessionName)
		if err != nil {
			return err
		}
	}
	if *action == "reject_prepared_assets" {
		if session == nil {
			return errors.New("--session is required to reject a prepared asset batch")
		}
		return rejectPreparedGoogleAdsAssets(session, stdout)
	}
	var client *evumarketing.Client
	// A job that carries a user's account uses only that account, and only to read.
	user, _ := ctx.Value(googleAdsCredentialsKey{}).(*googleAdsCredentials)
	if user != nil {
		if *action != "list_accessible_customers" && *action != "query_ads_metrics" {
			return errors.New("a connected Google Ads account can only be used for reports for now")
		}
		client = newUserGoogleAdsClient(ctx, user.AccessToken)
		*customerID = user.CustomerID
	} else if client, err = evumarketing.NewClientFromEnv(ctx); err != nil {
		return err
	}
	agent := evumarketing.NewAgent(client)
	var arguments map[string]any
	callName := *action
	switch *action {
	case "list_accessible_customers":
		arguments = map[string]any{}
	case "query_ads_metrics":
		if strings.TrimSpace(*gaql) == "" {
			return errors.New("--gaql is required for query_ads_metrics")
		}
		arguments = map[string]any{"customerId": queryCustomerID(*customerID), "gaql": *gaql}
	case "create_asset_or_mutate":
		if strings.TrimSpace(*operationsJSON) == "" {
			return errors.New("--operations is required for create_asset_or_mutate")
		}
		var operations []any
		if err := json.Unmarshal([]byte(*operationsJSON), &operations); err != nil {
			return fmt.Errorf("parse --operations JSON: %w", err)
		}
		arguments = map[string]any{"customerId": *customerID, "operations": operations}
	case "generate_and_upload_assets":
		if strings.TrimSpace(*inputFile) == "" || strings.TrimSpace(*adtype) == "" {
			return errors.New("--file and --adtype are required for generate_and_upload_assets")
		}
		dir := *outputDir
		if ctx.Value(serverJobExecutionKey{}) == true {
			dir, err = os.MkdirTemp("", "evumarketing-assets-")
			if err != nil {
				return fmt.Errorf("create temporary asset directory: %w", err)
			}
			defer os.RemoveAll(dir)
		} else if dir == "" {
			home, homeErr := os.UserHomeDir()
			if homeErr != nil {
				return homeErr
			}
			dir = filepath.Join(home, "evueditout")
		}
		operations, assetFiles, err := renderGoogleAssetOperations(ctx, *adtype, *inputFile, *logoFile, dir, *fit, *padding, stdout, stderr)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(stdout, "Prepared %d Google Ads image assets from evuads outputs.\n", len(assetFiles)); err != nil {
			return err
		}
		arguments = map[string]any{"customerId": *customerID, "operations": operations}
		callName = "upload_assets_to_google_ads"
	case "upload_prepared_assets":
		if session == nil || session.state.PendingGoogleAssets == nil {
			return errors.New("--session has no pending Google Ads asset batch")
		}
		if strings.TrimSpace(*customerID) == "" {
			return errors.New("--customer-id is required to upload prepared assets")
		}
		operations, err := googleAssetOperationsFromPending(session.state.PendingGoogleAssets)
		if err != nil {
			return err
		}
		arguments = map[string]any{"customerId": *customerID, "operations": operations}
		callName = "upload_assets_to_google_ads"
	}
	encoded, err := json.Marshal(arguments)
	if err != nil {
		return err
	}
	result, err := agent.Call(ctx, callName, encoded)
	if err != nil {
		return err
	}
	if *action != "create_asset_or_mutate" && *action != "generate_and_upload_assets" && *action != "upload_prepared_assets" {
		if server, _ := ctx.Value(serverJobExecutionKey{}).(bool); server {
			result, err = googleAdsReport(*action, result)
			if err != nil {
				return err
			}
		}
		_, err = fmt.Fprintln(stdout, string(result))
		return err
	}
	if *action == "create_asset_or_mutate" {
		_, err = fmt.Fprintf(stdout, "Validation preview only; nothing was uploaded. To submit generated assets, ask evuai to upload them to Google Ads.\n%s\n", string(result))
		return err
	}
	if _, err := fmt.Fprintln(stdout, string(result)); err != nil {
		return err
	}
	if *action == "upload_prepared_assets" && session != nil {
		session.state.PendingGoogleAssets = nil
		if err := persistPlannerSession(session); err != nil {
			return fmt.Errorf("upload succeeded but could not clear the session's pending batch: %w", err)
		}
	}
	return nil
}

func googleAssetOperationsFromPending(batch *pendingGoogleAdsAssets) ([]any, error) {
	if batch == nil || len(batch.Files) == 0 {
		return nil, errors.New("no pending Google Ads image assets")
	}
	catalog, err := loadAdsCatalog()
	if err != nil {
		return nil, err
	}
	campaign, ok := catalog.Campaigns[batch.AdType]
	if batch.AdType == "fixed_display" {
		campaign = adsCampaign{Name: "Fixed-size Display Ads"}
		for _, size := range catalog.FixedDisplay.Sizes {
			size.Type = "image"
			campaign.Assets = append(campaign.Assets, size)
		}
		ok = len(campaign.Assets) > 0
	}
	if !ok {
		return nil, fmt.Errorf("unknown pending Google Ads type %q", batch.AdType)
	}
	fileSet := make(map[string]bool, len(batch.Files))
	outputDir, err := filepath.Abs(batch.OutputDir)
	if err != nil {
		return nil, err
	}
	for _, file := range batch.Files {
		absolute, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		if filepath.Dir(absolute) != outputDir || !strings.HasSuffix(filepath.Base(absolute), "_"+batch.AdType+".jpg") {
			return nil, fmt.Errorf("pending asset %q is outside the expected output batch", absolute)
		}
		fileSet[absolute] = true
	}
	operations := make([]any, 0, len(campaign.Assets))
	for _, asset := range campaign.Assets {
		source := batch.SourceFile
		if asset.Type == "logo" {
			if batch.LogoFile == "" {
				continue
			}
			source = batch.LogoFile
		}
		stem := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
		name := fmt.Sprintf("%s_%s_%s.jpg", stem, asset.ID, batch.AdType)
		file := filepath.Join(batch.OutputDir, name)
		absolute, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		if !fileSet[absolute] {
			return nil, fmt.Errorf("pending asset %q is not in the session batch", absolute)
		}
		info, err := os.Lstat(absolute)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("pending asset %q is missing or is not a regular file", absolute)
		}
		content, err := os.ReadFile(absolute)
		if err != nil {
			return nil, fmt.Errorf("read pending asset %q: %w", absolute, err)
		}
		maxSize := int64(catalog.Output.MaxFileSizeMB) * 1024 * 1024
		if batch.AdType == "fixed_display" {
			maxSize = int64(catalog.FixedDisplay.MaxFileSizeKB) * 1024
		}
		if int64(len(content)) > maxSize {
			return nil, fmt.Errorf("pending asset %q exceeds the configured Google Ads file size limit", filepath.Base(absolute))
		}
		operations = append(operations, map[string]any{"create": map[string]any{
			"name": fmt.Sprintf("%s %s %s", stem, batch.AdType, asset.ID),
			"imageAsset": map[string]any{
				"data": base64.StdEncoding.EncodeToString(content), "fileSize": strconv.Itoa(len(content)), "mimeType": "IMAGE_JPEG",
				"fullSize": map[string]any{"widthPixels": strconv.Itoa(asset.Width), "heightPixels": strconv.Itoa(asset.Height)},
			},
		}})
	}
	if len(operations) == 0 {
		return nil, errors.New("pending batch contains no uploadable Google Ads assets")
	}
	return operations, nil
}

func rejectPreparedGoogleAdsAssets(session *plannerSession, stdout io.Writer) error {
	if session == nil || session.state.PendingGoogleAssets == nil {
		return errors.New("this session has no pending Google Ads assets")
	}
	batch := session.state.PendingGoogleAssets
	outputDir, err := filepath.Abs(batch.OutputDir)
	if err != nil {
		return err
	}
	removed := 0
	for _, file := range batch.Files {
		absolute, err := filepath.Abs(file)
		if err != nil {
			return err
		}
		if filepath.Dir(absolute) != outputDir || !strings.HasSuffix(filepath.Base(absolute), "_"+batch.AdType+".jpg") {
			return fmt.Errorf("refusing to delete asset outside the pending batch: %q", absolute)
		}
		info, err := os.Lstat(absolute)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to delete non-regular pending asset %q", absolute)
		}
		if err := os.Remove(absolute); err != nil {
			return fmt.Errorf("delete pending asset %q: %w", absolute, err)
		}
		removed++
	}
	session.state.PendingGoogleAssets = nil
	if err := persistPlannerSession(session); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "Rejected the pending batch and deleted %d local asset files. Google Ads was not changed. What should I change in the new creative brief?\n", removed)
	return err
}

// queryCustomerID falls back to GOOGLE_ADS_CUSTOMER_ID for read-only queries.
// Uploads and mutations always need an explicit --customer-id.
func queryCustomerID(flagValue string) string {
	if strings.TrimSpace(flagValue) != "" {
		return flagValue
	}
	return strings.TrimSpace(os.Getenv("GOOGLE_ADS_CUSTOMER_ID"))
}

func printMarketingHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evumarketing --platform google --action <action> [options]")
	fmt.Fprintln(w, "Actions:")
	fmt.Fprintln(w, "  list_accessible_customers")
	fmt.Fprintln(w, "  query_ads_metrics --customer-id <id> --gaql <SELECT query>")
	fmt.Fprintln(w, "  create_asset_or_mutate --customer-id <id> --operations '<JSON array>' (validate only)")
	fmt.Fprintln(w, "  generate_and_upload_assets --customer-id <id> --adtype <type> --file <image> [--logo <image>]")
	fmt.Fprintln(w, "  upload_prepared_assets --customer-id <id> --session <name>")
	fmt.Fprintln(w, "  reject_prepared_assets --session <name>")
	fmt.Fprintln(w, "OAuth environment: GOOGLE_ADS_CLIENT_ID, GOOGLE_ADS_CLIENT_SECRET, GOOGLE_ADS_REFRESH_TOKEN")
}

func renderGoogleAssetOperations(ctx context.Context, adtype, input, logo, outputDir, fit, padding string, stdout, stderr io.Writer) ([]any, []string, error) {
	catalog, err := loadAdsCatalog()
	if err != nil {
		return nil, nil, err
	}
	campaign, ok := catalog.Campaigns[adtype]
	if adtype == "fixed_display" {
		campaign = adsCampaign{Name: "Fixed-size Display Ads"}
		for _, size := range catalog.FixedDisplay.Sizes {
			size.Type = "image"
			campaign.Assets = append(campaign.Assets, size)
		}
		ok = len(campaign.Assets) > 0
	}
	if !ok {
		return nil, nil, fmt.Errorf("unknown --adtype %q", adtype)
	}
	args := []string{"--platform", "google", "--adtype", adtype, "--file", input, "--output-dir", outputDir, "--fit", fit, "--padding", padding}
	if logo != "" {
		args = append(args, "--logo", logo)
	}
	if err := (adsTool{}).RunContext(ctx, args, stdout, stderr); err != nil {
		return nil, nil, fmt.Errorf("generate campaign images: %w", err)
	}
	stem := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	operations := make([]any, 0, len(campaign.Assets))
	files := make([]string, 0, len(campaign.Assets))
	for _, asset := range campaign.Assets {
		assetStem := stem
		if asset.Type == "logo" && logo == "" {
			continue
		}
		if asset.Type == "logo" {
			assetStem = strings.TrimSuffix(filepath.Base(logo), filepath.Ext(logo))
		}
		name := fmt.Sprintf("%s_%s_%s.jpg", assetStem, asset.ID, adtype)
		path := filepath.Join(outputDir, name)
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("read generated image %q: %w", name, err)
		}
		operations = append(operations, map[string]any{"create": map[string]any{
			"name": fmt.Sprintf("%s %s %s", assetStem, adtype, asset.ID),
			"imageAsset": map[string]any{
				"data":     base64.StdEncoding.EncodeToString(content),
				"fileSize": strconv.Itoa(len(content)),
				"mimeType": "IMAGE_JPEG",
				"fullSize": map[string]any{"widthPixels": strconv.Itoa(asset.Width), "heightPixels": strconv.Itoa(asset.Height)},
			},
		}})
		files = append(files, path)
	}
	if len(operations) == 0 {
		return nil, nil, errors.New("no generated images are available to upload")
	}
	return operations, files, nil
}

// googleAdsReport wraps a query result like the other ads modules do, with a
// readable answer beside the data.
func googleAdsReport(action string, result json.RawMessage) (json.RawMessage, error) {
	var data any
	decoder := json.NewDecoder(bytes.NewReader(result))
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil {
		return nil, fmt.Errorf("decode Google Ads result: %w", err)
	}
	return json.MarshalIndent(map[string]any{"action": action, "answer": googleAdsAnswer(data), "data": data}, "", "  ")
}
