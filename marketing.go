package main

import (
	"bufio"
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
	return "access Google Ads accounts, query metrics, and create validated assets with approval"
}
func (marketingTool) Run(args []string, stdout, stderr io.Writer) error {
	return (marketingTool{}).RunContext(context.Background(), args, stdout, stderr)
}

func (marketingTool) RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evumarketing", flag.ContinueOnError)
	fs.SetOutput(stderr)
	platform := fs.String("platform", "", "marketing platform (google)")
	action := fs.String("action", "", "list_accessible_customers, query_ads_metrics, create_asset_or_mutate, or generate_and_upload_assets")
	customerID := fs.String("customer-id", "", "Google Ads customer ID (ten digits; hyphens optional)")
	gaql := fs.String("gaql", "", "read-only Google Ads Query Language SELECT query")
	operationsJSON := fs.String("operations", "", "JSON array of Google Ads asset mutation operations")
	adtype := fs.String("adtype", "", "campaign image preset: performance_max, demand_gen, responsive_display, search_image_assets, or fixed_display")
	inputFile := fs.String("file", "", "source image to render and upload")
	logoFile := fs.String("logo", "", "optional logo image to render and upload")
	fit := fs.String("fit", "pad", "image fit mode: pad or crop")
	padding := fs.String("padding", "blur", "padding mode: blur, auto, or #RRGGBB")
	outputDir := fs.String("output-dir", "", "generated image output directory (default ~/evueditout)")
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
	if *action != "list_accessible_customers" && *action != "query_ads_metrics" && *action != "create_asset_or_mutate" && *action != "generate_and_upload_assets" {
		return errors.New("unsupported --action")
	}
	client, err := evumarketing.NewClientFromEnv(ctx)
	if err != nil {
		return err
	}
	agent := evumarketing.NewAgent(client)
	var arguments map[string]any
	switch *action {
	case "list_accessible_customers":
		arguments = map[string]any{}
	case "query_ads_metrics":
		if strings.TrimSpace(*gaql) == "" {
			return errors.New("--gaql is required for query_ads_metrics")
		}
		arguments = map[string]any{"customerId": *customerID, "gaql": *gaql}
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
	}
	encoded, err := json.Marshal(arguments)
	if err != nil {
		return err
	}
	result, err := agent.Call(ctx, *action, encoded)
	if err != nil {
		return err
	}
	if *action != "create_asset_or_mutate" && *action != "generate_and_upload_assets" {
		_, err = fmt.Fprintln(stdout, string(result))
		return err
	}
	if _, err := fmt.Fprintln(stdout, string(result)); err != nil {
		return err
	}
	var proposal struct {
		ProposalID string `json:"proposalId"`
	}
	if err := json.Unmarshal(result, &proposal); err != nil {
		return err
	}
	if proposal.ProposalID == "" {
		return errors.New("asset validation returned no approval proposal")
	}
	if ctx.Value(serverJobExecutionKey{}) == true {
		_, err := fmt.Fprintln(stdout, "Server-side approval is not available yet. Run this module locally to review and approve the proposal.")
		return err
	}
	if _, err := fmt.Fprint(stderr, "Review the validation above. Type APPLY to create this asset: "); err != nil {
		return err
	}
	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if strings.TrimSpace(answer) != "APPLY" {
		return errors.New("asset mutation canceled; no changes were made")
	}
	result, err = agent.ApproveProposal(ctx, proposal.ProposalID)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(result))
	return err
}

func printMarketingHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evumarketing --platform google --action <action> [options]")
	fmt.Fprintln(w, "Actions:")
	fmt.Fprintln(w, "  list_accessible_customers")
	fmt.Fprintln(w, "  query_ads_metrics --customer-id <id> --gaql <SELECT query>")
	fmt.Fprintln(w, "  create_asset_or_mutate --customer-id <id> --operations '<JSON array>'")
	fmt.Fprintln(w, "  generate_and_upload_assets --customer-id <id> --adtype <type> --file <image> [--logo <image>]")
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
		if asset.Type == "logo" && logo == "" {
			continue
		}
		name := fmt.Sprintf("%s_%s_%s.jpg", stem, asset.ID, adtype)
		path := filepath.Join(outputDir, name)
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("read generated image %q: %w", name, err)
		}
		operations = append(operations, map[string]any{"create": map[string]any{
			"name": fmt.Sprintf("%s %s %s", stem, adtype, asset.ID),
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
