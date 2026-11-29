package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

type imageFilterTool struct{}

func (imageFilterTool) Name() string        { return "evufilters" }
func (imageFilterTool) Description() string { return "apply a named filter to a still image" }

type imageFilter struct {
	name        string
	description string
	filterGraph string
	tags        []string
	properties  *imageFilterProperties
}

type imageFilterProperties struct {
	ExposureEV float64 `json:"exposureEV"`
	Contrast   float64 `json:"contrast"`
	Saturation float64 `json:"saturation"`
	Warmth     float64 `json:"warmth"`
	Texture    float64 `json:"texture"`
}

type imageAdjustments struct {
	strength    float64
	exposure    float64
	brightness  float64
	contrast    float64
	saturation  float64
	temperature float64
	tint        float64
}

type imageResizeSize struct {
	width  int
	height int
}

var imageResizeSizes = map[string]imageResizeSize{
	"square":                {width: 1080, height: 1080},
	"portrait":              {width: 1080, height: 1350},
	"story":                 {width: 1080, height: 1920},
	"landscape":             {width: 1920, height: 1080},
	"youtube":               {width: 1280, height: 720},
	"instagram":             {width: 1080, height: 1920},
	"facebook":              {width: 1080, height: 1920}, // compatibility alias for Facebook Reels
	"facebook-video":        {width: 1280, height: 720},
	"facebook-feed":         {width: 1080, height: 1350},
	"facebook-square":       {width: 1080, height: 1080},
	"facebook-reels":        {width: 1080, height: 1920},
	"facebook-link-preview": {width: 1200, height: 630},
}

//go:embed image_filters.json
var imageFilterConfig embed.FS

type imageFilterJSON struct {
	ID          string                 `json:"id"`
	Description string                 `json:"description"`
	FilterGraph string                 `json:"filterGraph"`
	Tags        []string               `json:"tags"`
	Properties  *imageFilterProperties `json:"properties"`
}

func loadImageFilterCatalog(data []byte) ([]imageFilter, error) {
	var catalog struct {
		Version int               `json:"version"`
		Filters []imageFilterJSON `json:"filters"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("parse image filter catalog: %w", err)
	}
	if catalog.Version != 1 {
		return nil, fmt.Errorf("unsupported image filter catalog version %d", catalog.Version)
	}
	if len(catalog.Filters) == 0 {
		return nil, errors.New("image filter catalog must define at least one filter")
	}
	filters := make([]imageFilter, 0, len(catalog.Filters))
	seen := make(map[string]bool, len(catalog.Filters))
	for _, item := range catalog.Filters {
		if strings.TrimSpace(item.ID) == "" || seen[item.ID] {
			return nil, fmt.Errorf("image filter catalog contains an empty or duplicate id %q", item.ID)
		}
		if strings.TrimSpace(item.Description) == "" || (strings.TrimSpace(item.FilterGraph) == "" && item.Properties == nil) {
			return nil, fmt.Errorf("image filter %q: description and either filterGraph or properties are required", item.ID)
		}
		if item.Properties != nil {
			if item.FilterGraph != "" {
				return nil, fmt.Errorf("image filter %q: define filterGraph or properties, not both", item.ID)
			}
			if err := validateImageFilterProperties(*item.Properties); err != nil {
				return nil, fmt.Errorf("image filter %q: %w", item.ID, err)
			}
		}
		if err := validateTagList("image filter "+item.ID, item.Tags); err != nil {
			return nil, err
		}
		seen[item.ID] = true
		filters = append(filters, imageFilter{name: item.ID, description: item.Description, filterGraph: item.FilterGraph, tags: item.Tags, properties: item.Properties})
	}
	return filters, nil
}

func validateImageFilterProperties(properties imageFilterProperties) error {
	if properties.ExposureEV < -5 || properties.ExposureEV > 5 {
		return errors.New("exposureEV must be between -5 and 5")
	}
	if properties.Contrast <= 0 || properties.Contrast > 3 {
		return errors.New("contrast must be greater than 0 and at most 3")
	}
	if properties.Saturation < 0 || properties.Saturation > 3 {
		return errors.New("saturation must be between 0 and 3")
	}
	if properties.Warmth < -1 || properties.Warmth > 1 {
		return errors.New("warmth must be between -1 and 1")
	}
	if properties.Texture < -1.5 || properties.Texture > 1.5 {
		return errors.New("texture must be between -1.5 and 1.5")
	}
	return nil
}

func (item imageFilter) graph() string {
	if item.properties == nil {
		return item.filterGraph
	}
	p := item.properties
	parts := []string{
		fmt.Sprintf("exposure=exposure=%g", p.ExposureEV),
		fmt.Sprintf("eq=contrast=%g:saturation=%g", p.Contrast, p.Saturation),
	}
	if p.Warmth != 0 {
		warmth := p.Warmth * 0.4
		parts = append(parts, fmt.Sprintf("colorbalance=rs=%g:gs=%g:bs=%g:rm=%g:gm=%g:bm=%g:rh=%g:gh=%g:bh=%g", warmth, -warmth*0.15, -warmth, warmth, -warmth*0.15, -warmth, warmth, -warmth*0.15, -warmth))
	}
	if p.Texture != 0 {
		parts = append(parts, fmt.Sprintf("unsharp=5:5:%g:5:5:0", p.Texture))
	}
	return strings.Join(parts, ",")
}

func loadEmbeddedImageFilters() ([]imageFilter, error) {
	data, err := imageFilterConfig.ReadFile("image_filters.json")
	if err != nil {
		return nil, fmt.Errorf("read embedded image filter catalog: %w", err)
	}
	return loadImageFilterCatalog(data)
}

func (imageFilterTool) Run(args []string, stdout, stderr io.Writer) error {
	return (imageFilterTool{}).RunContext(context.Background(), args, stdout, stderr)
}

func (imageFilterTool) RunContext(parent context.Context, args []string, stdout, stderr io.Writer) error {
	if handled, err := runImageFilterFolderBatch(args, stdout, stderr); handled {
		return err
	}
	filters, err := loadEmbeddedImageFilters()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("evufilters", flag.ContinueOnError)
	fs.SetOutput(stderr)
	filterName := fs.String("filter", "", "image filter to apply, or all to generate every filter")
	input := fs.String("file", "", "input image file")
	output := fs.String("output", "", "output image filename (written to ~/evueditout)")
	resize := fs.String("resize", "", "resize preset: square, portrait, story, or landscape (center-crops to exact dimensions)")
	format := fs.String("format", "", "output format: jpg, png, or webp (can add extension to --output)")
	quality := fs.Int("quality", -1, "JPEG/WebP quality from 1 to 100 (default: 90; PNG is lossless)")
	strength := fs.Float64("strength", 100, "filter strength from 0 (original) to 100 (full effect)")
	exposure := fs.Float64("exposure", 0, "exposure adjustment in stops from -2 to 2")
	brightness := fs.Float64("brightness", 0, "brightness adjustment from -1 to 1")
	contrast := fs.Float64("contrast", 1, "contrast multiplier from 0.1 to 3")
	saturation := fs.Float64("saturation", 1, "color saturation multiplier from 0 to 3")
	temperature := fs.Float64("temperature", 0, "blue-to-warm color adjustment from -1 (cool) to 1 (warm)")
	tint := fs.Float64("tint", 0, "green-to-magenta color adjustment from -1 to 1")
	list := fs.Bool("list", false, "list available image filters")
	fs.Usage = func() { printImageFilterHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *list {
		if *filterName != "" || *input != "" || *output != "" || *resize != "" || *format != "" || *quality != -1 || *strength != 100 || *exposure != 0 || *brightness != 0 || *contrast != 1 || *saturation != 1 || *temperature != 0 || *tint != 0 {
			return errors.New("--list cannot be combined with filter application options")
		}
		printImageFilterList(stdout, filters)
		return nil
	}
	allFilters := *filterName == "all"
	selected, ok := findImageFilter(filters, *filterName)
	if !ok && !allFilters {
		return fmt.Errorf("unknown image filter %q; available filters: %s", *filterName, strings.Join(imageFilterNames(filters), ", "))
	}
	if *input == "" || *output == "" {
		return errors.New("--file and --output are required")
	}
	resizeSize, resizing := imageResizeSizes[*resize]
	if *resize != "" && !resizing {
		return fmt.Errorf("unknown resize size %q; available sizes: %s", *resize, strings.Join(imageResizeSizeNames(), ", "))
	}
	if *quality != -1 && (*quality < 1 || *quality > 100) {
		return errors.New("--quality must be between 1 and 100")
	}
	adjustments := imageAdjustments{strength: *strength, exposure: *exposure, brightness: *brightness, contrast: *contrast, saturation: *saturation, temperature: *temperature, tint: *tint}
	if err := validateImageAdjustments(adjustments); err != nil {
		return err
	}
	inputExt := strings.ToLower(filepath.Ext(*input))
	if !supportedImageExtension(inputExt) {
		return fmt.Errorf("unsupported input image format %q; supported formats: .jpg, .jpeg, .png, .webp", inputExt)
	}
	outputName := *output
	outputExt := strings.ToLower(filepath.Ext(outputName))
	if *format != "" {
		formatExt, ok := imageFormatExtension(*format)
		if !ok {
			return errors.New("--format must be jpg, png, or webp")
		}
		if outputExt != "" && !sameImageFormat(outputExt, formatExt) {
			return fmt.Errorf("output filename extension %q conflicts with --format %q", outputExt, *format)
		}
		if outputExt == "" {
			outputName += formatExt
		}
		outputExt = formatExt
	}
	if !supportedImageExtension(outputExt) {
		return fmt.Errorf("unsupported output image format %q; supported formats: .jpg, .jpeg, .png, .webp", outputExt)
	}
	if outputExt == ".png" && *quality != -1 {
		return errors.New("--quality applies to JPEG and WebP; PNG is lossless")
	}
	if outputName == "." || outputName == ".." || strings.ContainsAny(outputName, `/\\`) || filepath.Base(outputName) != outputName {
		return errors.New("--output must be a filename only; files are written to ~/evueditout")
	}
	inPath, err := filepath.Abs(*input)
	if err != nil {
		return fmt.Errorf("resolve input path: %w", err)
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find home directory for output: %w", err)
	}
	outputDir := filepath.Join(homeDir, "evueditout")
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("create output directory %q: %w", outputDir, err)
	}
	outputNames := []string{outputName}
	selectedFilters := []imageFilter{selected}
	if allFilters {
		selectedFilters = filters
		outputNames = make([]string, 0, len(filters))
		ext := filepath.Ext(outputName)
		base := strings.TrimSuffix(outputName, ext)
		for _, item := range filters {
			outputNames = append(outputNames, base+"-"+item.name+ext)
		}
	}
	outPaths := make([]string, len(outputNames))
	inPath = filepath.Clean(inPath)
	for i, name := range outputNames {
		outPaths[i] = filepath.Join(outputDir, name)
		if inPath == outPaths[i] {
			return errors.New("input and output must be different paths")
		}
	}
	info, err := os.Stat(inPath)
	if err != nil {
		return fmt.Errorf("read input image %q: %w", *input, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("input image %q is not a regular file", *input)
	}
	for _, name := range outputNames {
		if _, err := os.Stat(filepath.Join(outputDir, name)); err == nil {
			return fmt.Errorf("output %q already exists; choose another filename", name)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("check output %q: %w", name, err)
		}
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return errors.New("ffprobe was not found on PATH; install FFmpeg and try again")
	}
	if _, err := probeVideoDimensionsContext(parent, ffprobe, inPath); err != nil {
		return fmt.Errorf("inspect input image: %w", err)
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("FFmpeg was not found on PATH; install FFmpeg and try again")
	}
	ctx, cancel := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	for i, item := range selectedFilters {
		graph := item.graph()
		resizeGraph := ""
		if resizing {
			resizeGraph = fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=increase:flags=bicubic,crop=%d:%d", resizeSize.width, resizeSize.height, resizeSize.width, resizeSize.height)
		}
		filterComplex := buildImageFilterComplex(graph, adjustments, resizeGraph)
		argsFFmpeg := []string{"-nostdin", "-hide_banner", "-n", "-i", inPath, "-filter_complex", filterComplex, "-map", "[out]", "-frames:v", "1"}
		switch outputExt {
		case ".jpg", ".jpeg":
			qualityValue := *quality
			if qualityValue == -1 {
				qualityValue = 90
			}
			q := 31 - int(float64(qualityValue-1)*29/99+0.5)
			argsFFmpeg = append(argsFFmpeg, "-c:v", "mjpeg", "-q:v", fmt.Sprint(q))
		case ".png":
			argsFFmpeg = append(argsFFmpeg, "-c:v", "png", "-compression_level", "6")
		case ".webp":
			q := 90
			if *quality != -1 {
				q = *quality
			}
			argsFFmpeg = append(argsFFmpeg, "-c:v", "libwebp", "-quality", fmt.Sprint(q), "-compression_level", "6")
		}
		argsFFmpeg = append(argsFFmpeg, "-update", "1", outPaths[i])
		cmd := exec.CommandContext(ctx, ffmpeg, argsFFmpeg...)
		cmd.Stdout, cmd.Stderr = stdout, stderr
		fmt.Fprintf(stderr, "Applying %q image filter...\n", item.name)
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return errors.New("image processing cancelled")
			}
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return fmt.Errorf("FFmpeg failed for filter %q with exit code %d", item.name, exitErr.ExitCode())
			}
			return fmt.Errorf("run FFmpeg for filter %q: %w", item.name, err)
		}
		fmt.Fprintf(stdout, "Wrote %s\n", outPaths[i])
	}
	return nil
}

func validateImageAdjustments(a imageAdjustments) error {
	if a.strength < 0 || a.strength > 100 {
		return errors.New("--strength must be between 0 and 100")
	}
	if a.exposure < -2 || a.exposure > 2 {
		return errors.New("--exposure must be between -2 and 2")
	}
	if a.brightness < -1 || a.brightness > 1 {
		return errors.New("--brightness must be between -1 and 1")
	}
	if a.contrast < 0.1 || a.contrast > 3 {
		return errors.New("--contrast must be between 0.1 and 3")
	}
	if a.saturation < 0 || a.saturation > 3 {
		return errors.New("--saturation must be between 0 and 3")
	}
	if a.temperature < -1 || a.temperature > 1 {
		return errors.New("--temperature must be between -1 and 1")
	}
	if a.tint < -1 || a.tint > 1 {
		return errors.New("--tint must be between -1 and 1")
	}
	return nil
}

// Split and blend only when strength is below 100, so full strength retains the
// original filter rendering path. Color controls are applied after the blend.
func buildImageFilterComplex(filterGraph string, a imageAdjustments, resizeGraph string) string {
	var parts []string
	source := "[0:v]"
	if resizeGraph != "" {
		parts = append(parts, "[0:v]"+resizeGraph+"[source]")
		source = "[source]"
	}
	if a.strength < 100 && filterGraph != "" {
		parts = append(parts, fmt.Sprintf("%ssplit=2[base][effect];[effect]%s[filtered];[base][filtered]blend=all_expr='A*(1-%g)+B*%g':shortest=1[look]", source, filterGraph, a.strength/100, a.strength/100))
	} else if filterGraph != "" {
		parts = append(parts, source+filterGraph+"[look]")
	} else {
		parts = append(parts, source+"null[look]")
	}
	controls := make([]string, 0, 3)
	if a.exposure != 0 {
		controls = append(controls, fmt.Sprintf("exposure=exposure=%g", a.exposure))
	}
	if a.brightness != 0 || a.contrast != 1 || a.saturation != 1 {
		controls = append(controls, fmt.Sprintf("eq=brightness=%g:contrast=%g:saturation=%g", a.brightness, a.contrast, a.saturation))
	}
	if a.temperature != 0 || a.tint != 0 {
		warm, magenta := a.temperature*0.2, a.tint*0.2
		controls = append(controls, fmt.Sprintf("colorbalance=rs=%g:gs=%g:bs=%g:rm=%g:gm=%g:bm=%g:rh=%g:gh=%g:bh=%g", warm+magenta, -magenta, -warm, warm+magenta, -magenta, -warm, warm+magenta, -magenta, -warm))
	}
	if len(controls) == 0 {
		parts = append(parts, "[look]null[out]")
	} else {
		parts = append(parts, "[look]"+strings.Join(controls, ",")+"[out]")
	}
	return strings.Join(parts, ";")
}

func findImageFilter(filters []imageFilter, name string) (imageFilter, bool) {
	for _, item := range filters {
		if item.name == name {
			return item, true
		}
	}
	return imageFilter{}, false
}

func imageFilterNames(filters []imageFilter) []string {
	names := make([]string, 0, len(filters)+1)
	names = append(names, "all")
	for _, item := range filters {
		names = append(names, item.name)
	}
	return names
}

func supportedImageExtension(ext string) bool {
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	default:
		return false
	}
}

func imageFormatExtension(format string) (string, bool) {
	switch strings.ToLower(format) {
	case "jpg", "jpeg":
		return ".jpg", true
	case "png":
		return ".png", true
	case "webp":
		return ".webp", true
	default:
		return "", false
	}
}

func sameImageFormat(ext, canonical string) bool {
	if ext == ".jpeg" {
		ext = ".jpg"
	}
	return ext == canonical
}

func imageResizeSizeNames() []string {
	return []string{"facebook", "facebook-feed", "facebook-link-preview", "facebook-reels", "facebook-square", "facebook-video", "instagram", "landscape", "portrait", "square", "story", "youtube"}
}

func printImageFilterList(w io.Writer, filters []imageFilter) {
	fmt.Fprintln(w, "Available image filters:")
	fmt.Fprintln(w, "  all            Generate one output for each available filter.")
	for _, item := range filters {
		fmt.Fprintf(w, "  %-14s %s\n", item.name, item.description)
		if p := item.properties; p != nil {
			fmt.Fprintf(w, "                 exposureEV=%+.2f contrast=%.2f saturation=%.2f warmth=%+.2f texture=%+.2f\n", p.ExposureEV, p.Contrast, p.Saturation, p.Warmth, p.Texture)
		}
	}
}

func printImageFilterHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evufilters --filter <name|all> --file <inputImage> --output <outputImage>")
	fmt.Fprintln(w, "       evuedit --module evufilters --filter <name|all> --input-dir <folder> --output <outputImage>")
	fmt.Fprintln(w, "Apply a named filter to a still image. Output is written to ~/evueditout.")
	fmt.Fprintln(w, "Supported formats: JPEG, PNG, and WebP. Without --resize, output preserves the image dimensions.")
	fmt.Fprintln(w, "Resize presets: square (1080x1080), portrait (1080x1350), story/instagram/facebook-reels (1080x1920), landscape (1920x1080), youtube/facebook-video (1280x720), facebook-feed (1080x1350), facebook-square (1080x1080), facebook-link-preview (1200x630); facebook aliases facebook-reels.")
	fmt.Fprintln(w, "--format selects jpg, png, or webp. --quality sets JPEG/WebP quality from 1 to 100; PNG is lossless.")
	fmt.Fprintln(w, "Adjust the look with --strength 0-100, --exposure -2..2, --brightness -1..1, --contrast 0.1..3, --saturation 0..3, --temperature -1..1, and --tint -1..1.")
	fmt.Fprintln(w, "Use --input-dir <folder> to apply the same filter and resize/format settings to supported images.")
	fmt.Fprintln(w, "Batch outputs use each input filename plus the selected filter name.")
	fmt.Fprintln(w, "Use --list to list the available filters.")
	fmt.Fprintln(w, "With --filter all, --output is a filename base; outputs are named <base>-<filter>.<ext>.")
	fmt.Fprintln(w)
	filters, err := loadEmbeddedImageFilters()
	if err != nil {
		fmt.Fprintf(w, "Unable to load image filter catalog: %v\n", err)
		return
	}
	printImageFilterList(w, filters)
}
