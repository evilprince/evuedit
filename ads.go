package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

//go:embed ads_templates.json
var adsConfig embed.FS

type adsAsset struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}
type adsCampaign struct {
	Name   string     `json:"name"`
	Assets []adsAsset `json:"assets"`
}
type adsCatalog struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
	Output   struct {
		Format           string `json:"format"`
		Quality          int    `json:"quality"`
		ColorSpace       string `json:"colorSpace"`
		MaxFileSizeMB    int    `json:"maxFileSizeMB"`
		PreserveOriginal bool   `json:"preserveOriginal"`
	} `json:"output"`
	Campaigns    map[string]adsCampaign `json:"campaigns"`
	FixedDisplay struct {
		MaxFileSizeKB int        `json:"maxFileSizeKB"`
		Sizes         []adsAsset `json:"sizes"`
	} `json:"fixed_display"`
}
type adsTool struct{}

func (adsTool) Name() string { return "evuads" }
func (adsTool) Description() string {
	return "create Google Ads image assets from JSON campaign size definitions"
}

func loadAdsCatalog() (adsCatalog, error) {
	b, err := adsConfig.ReadFile("ads_templates.json")
	if err != nil {
		return adsCatalog{}, err
	}
	var c adsCatalog
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("parse ads_templates.json: %w", err)
	}
	if c.Version != "1.0" || c.Platform != "google_ads" || c.Output.Format != "jpg" || c.Output.Quality < 1 || c.Output.Quality > 100 || c.Output.ColorSpace != "sRGB" || c.Output.MaxFileSizeMB < 1 || len(c.Campaigns) == 0 {
		return c, errors.New("ads_templates.json has an unsupported version or invalid output/campaign configuration")
	}
	for id, campaign := range c.Campaigns {
		if len(campaign.Assets) == 0 {
			return c, fmt.Errorf("campaign %q has no assets", id)
		}
		seen := map[string]bool{}
		for _, a := range campaign.Assets {
			if a.ID == "" || seen[a.ID] || (a.Type != "image" && a.Type != "logo") || a.Width < 1 || a.Height < 1 {
				return c, fmt.Errorf("campaign %q has an invalid or duplicate asset %q", id, a.ID)
			}
			seen[a.ID] = true
		}
	}
	return c, nil
}

func (adsTool) Run(args []string, stdout, stderr io.Writer) error {
	return (adsTool{}).RunContext(context.Background(), args, stdout, stderr)
}

func (adsTool) RunContext(parent context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evuads", flag.ContinueOnError)
	fs.SetOutput(stderr)
	platform := fs.String("platform", "", "ad platform (google)")
	adtype := fs.String("adtype", "", "campaign/ad type from ads_templates.json")
	input := fs.String("file", "", "source image path")
	logo := fs.String("logo", "", "optional logo image path; renders logo asset sizes")
	outDir := fs.String("output-dir", "", "output directory (default ~/evueditout)")
	fit := fs.String("fit", "pad", "image fitting mode: pad (default, keeps the full image) or crop")
	padding := fs.String("padding", "blur", "pad background: blur (default), auto (sample image edges), or #RRGGBB")
	list := fs.Bool("list", false, "list supported Google Ads types")
	fs.Usage = func() { printAdsHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	catalog, err := loadAdsCatalog()
	if err != nil {
		return err
	}
	if *list {
		for id, c := range catalog.Campaigns {
			fmt.Fprintf(stdout, "%s\t%s\n", id, c.Name)
		}
		fmt.Fprintln(stdout, "fixed_display\tFixed-size Display Ads")
		return nil
	}
	if *platform != "google" {
		return errors.New("--platform must be google")
	}
	if *adtype == "" || *input == "" {
		return errors.New("--platform google, --adtype, and --file are required")
	}
	if *fit != "pad" && *fit != "crop" {
		return errors.New("--fit must be pad or crop")
	}
	if !validAdsPadding(*padding) {
		return errors.New("--padding must be blur, auto, or a hex color such as #f2ede7")
	}
	assets, ok := catalog.Campaigns[*adtype]
	if *adtype == "fixed_display" {
		assets = adsCampaign{Name: "Fixed-size Display Ads"}
		for _, size := range catalog.FixedDisplay.Sizes {
			size.Type = "image"
			assets.Assets = append(assets.Assets, size)
		}
		ok = len(assets.Assets) > 0
	}
	if !ok {
		return fmt.Errorf("unknown --adtype %q; use --list to see available types", *adtype)
	}
	inputPath, err := filepath.Abs(*input)
	if err != nil {
		return err
	}
	if err = checkAdsInput(inputPath); err != nil {
		return err
	}
	logoPath := ""
	if *logo != "" {
		logoPath, err = filepath.Abs(*logo)
		if err != nil {
			return err
		}
		if err = checkAdsInput(logoPath); err != nil {
			return err
		}
	}
	stem := strings.TrimSuffix(filepath.Base(inputPath), filepath.Ext(inputPath))
	dir := *outDir
	if dir == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return e
		}
		dir = filepath.Join(home, "evueditout")
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create output directory %q: %w", dir, err)
	}
	type job struct {
		asset         adsAsset
		input, output string
	}
	jobs := []job{}
	for _, a := range assets.Assets {
		src := inputPath
		if a.Type == "logo" {
			if logoPath == "" {
				continue
			}
			src = logoPath
		}
		out := filepath.Join(dir, fmt.Sprintf("%s_%s_%s.%s", stem, a.ID, *adtype, catalog.Output.Format))
		if filepath.Clean(src) == filepath.Clean(out) {
			return errors.New("input and output paths must differ")
		}
		if _, e := os.Stat(out); e == nil {
			return fmt.Errorf("output %q already exists", out)
		} else if !os.IsNotExist(e) {
			return fmt.Errorf("check output %q: %w", out, e)
		}
		jobs = append(jobs, job{a, src, out})
	}
	if logoPath == "" {
		for _, a := range assets.Assets {
			if a.Type == "logo" {
				fmt.Fprintln(stderr, "Logo asset sizes skipped; pass --logo to generate them.")
				break
			}
		}
	}
	if len(jobs) == 0 {
		return errors.New("no assets selected for rendering")
	}
	magick, err := findImageMagick()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	paddingColors := make(map[string]string)
	for _, j := range jobs {
		size := fmt.Sprintf("%dx%d", j.asset.Width, j.asset.Height)
		args := []string{}
		if *fit == "crop" {
			args = []string{j.input, "-auto-orient", "-resize", size + "^", "-gravity", "center", "-extent", size}
		} else {
			paddingColor := "#FFFFFF"
			switch strings.ToLower(*padding) {
			case "blur":
			case "auto":
				color, ok := paddingColors[j.input]
				if !ok {
					var colorErr error
					color, colorErr = adsEdgePaddingColor(ctx, magick, j.input)
					if colorErr != nil {
						return fmt.Errorf("sample padding color for %s: %w", filepath.Base(j.input), colorErr)
					}
					paddingColors[j.input] = color
				}
				paddingColor = color
			default:
				paddingColor = strings.ToUpper(*padding)
			}
			args = []string{"(", j.input, "-auto-orient", "-background", paddingColor, "-alpha", "remove", "-alpha", "off", "-resize", size + "^", "-gravity", "center", "-extent", size}
			if strings.EqualFold(*padding, "blur") {
				args = append(args, "-blur", "0x24")
			}
			args = append(args, ")", "(", j.input, "-auto-orient", "-resize", size, ")", "-gravity", "center", "-compose", "over", "-composite", "-background", paddingColor, "-alpha", "remove", "-alpha", "off")
		}
		args = append(args, "-colorspace", "sRGB", "-quality", fmt.Sprint(catalog.Output.Quality), j.output)
		if err := runThumbCommand(ctx, magick, args...); err != nil {
			return fmt.Errorf("render %s: %w", j.asset.ID, err)
		}
		info, e := os.Stat(j.output)
		if e != nil {
			return e
		}
		maxSize := int64(catalog.Output.MaxFileSizeMB) * 1024 * 1024
		if *adtype == "fixed_display" {
			maxSize = int64(catalog.FixedDisplay.MaxFileSizeKB) * 1024
		}
		if info.Size() > maxSize {
			os.Remove(j.output)
			return fmt.Errorf("%s exceeds configured file size limit; reduce quality or dimensions", filepath.Base(j.output))
		}
		fmt.Fprintf(stdout, "Wrote %s\n", j.output)
	}
	return nil
}

func validAdsPadding(value string) bool {
	switch strings.ToLower(value) {
	case "blur", "auto":
		return true
	}
	if len(value) != 7 || value[0] != '#' {
		return false
	}
	for _, r := range value[1:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

func adsEdgePaddingColor(ctx context.Context, magick, input string) (string, error) {
	dimensions, err := exec.CommandContext(ctx, magick, input, "-auto-orient", "-format", "%w %h", "info:").Output()
	if err != nil {
		return "", fmt.Errorf("read image dimensions: %w", err)
	}
	parts := strings.Fields(string(dimensions))
	if len(parts) != 2 {
		return "", errors.New("ImageMagick returned invalid image dimensions")
	}
	width, err := strconv.Atoi(parts[0])
	if err != nil {
		return "", err
	}
	height, err := strconv.Atoi(parts[1])
	if err != nil {
		return "", err
	}
	if width < 1 || height < 1 {
		return "", errors.New("image has invalid dimensions")
	}
	strip := min(width, height) / 20
	if strip < 1 {
		strip = 1
	}
	geometries := []string{
		fmt.Sprintf("%dx%d+0+0", width, strip),
		fmt.Sprintf("%dx%d+0+%d", width, strip, height-strip),
		fmt.Sprintf("%dx%d+0+0", strip, height),
		fmt.Sprintf("%dx%d+%d+0", strip, height, width-strip),
	}
	var channels [3]float64
	for _, geometry := range geometries {
		output, err := exec.CommandContext(ctx, magick, input, "-auto-orient", "-colorspace", "sRGB", "-background", "white", "-alpha", "remove", "-alpha", "off", "-crop", geometry, "+repage", "-format", "%[fx:mean.r],%[fx:mean.g],%[fx:mean.b]", "info:").Output()
		if err != nil {
			return "", fmt.Errorf("sample image edge: %w", err)
		}
		values := strings.Split(strings.TrimSpace(string(output)), ",")
		if len(values) != len(channels) {
			return "", errors.New("ImageMagick returned invalid edge color")
		}
		for i, value := range values {
			channel, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return "", fmt.Errorf("parse image edge color: %w", err)
			}
			channels[i] += channel / float64(len(geometries))
		}
	}
	return fmt.Sprintf("#%02X%02X%02X", uint8(math.Round(channels[0]*255)), uint8(math.Round(channels[1]*255)), uint8(math.Round(channels[2]*255))), nil
}

func checkAdsInput(path string) error {
	if !supportedImageExtension(strings.ToLower(filepath.Ext(path))) {
		return fmt.Errorf("unsupported image format %q; use .jpg, .jpeg, .png, or .webp", filepath.Ext(path))
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("read input image %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("input image %q is not a regular file", path)
	}
	return nil
}
func printAdsHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evuads --platform google --adtype <campaign> --file <image> [--logo <image>] [--output-dir <dir>]")
	fmt.Fprintln(w, "Create configured Google Ads image assets. Default fit pads to size without cropping; use --fit crop for center cropping.")
	fmt.Fprintln(w, "Padding: --padding blur (default), auto (sample edge colors), or #RRGGBB. Output names: <source>_<size>_<adtype>.jpg")
	fmt.Fprintln(w, "Logo sizes are generated when --logo is supplied. Default output directory: ~/evueditout.")
	fmt.Fprintln(w, "Use --list to list campaign types.")
}
