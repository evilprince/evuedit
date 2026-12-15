package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed damage_infer.py
var damageInferScript []byte

const damageDisclaimer = "Automated detections are assistive only and must be reviewed by a person before they are relied on."

type damageTool struct{}

func (damageTool) Name() string { return "evudamage" }
func (damageTool) Description() string {
	return "detect visible vehicle body damage in photos and write an annotated image plus a JSON report"
}

type damageDetection struct {
	Class      string     `json:"class"`
	Confidence float64    `json:"confidence"`
	BBox       [4]float64 `json:"bbox"`                  // x1, y1, x2, y2 in source-image pixels
	ID         int        `json:"id,omitempty"`          // serial number drawn on the annotated image
	AreaPct    float64    `json:"areaPercent,omitempty"` // share of the photo the box covers
	Size       string     `json:"size,omitempty"`        // small / medium / large, by area only
}

type damageRunnerImage struct {
	File       string            `json:"file"`
	Width      int               `json:"width"`
	Height     int               `json:"height"`
	Detections []damageDetection `json:"detections"`
	Annotated  string            `json:"annotated"`
	Error      string            `json:"error"`
}

type damageRunnerOutput struct {
	Model  string              `json:"model"`
	Images []damageRunnerImage `json:"images"`
}

type damageReport struct {
	Version             string            `json:"version"`
	Answer              string            `json:"answer"` // one-line readable result; the server shows it as the job answer
	Source              string            `json:"source"`
	Model               string            `json:"model"`
	ConfidenceThreshold float64           `json:"confidenceThreshold"`
	Image               damageImageSize   `json:"image"`
	Detections          []damageDetection `json:"detections"`
	Summary             map[string]int    `json:"summary"`
	AnnotatedImage      string            `json:"annotatedImage"`
	RequiresHumanReview bool              `json:"requiresHumanReview"`
	Disclaimer          string            `json:"disclaimer"`
}

type damageImageSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (damageTool) Run(args []string, stdout, stderr io.Writer) error {
	return (damageTool{}).RunContext(context.Background(), args, stdout, stderr)
}

func (damageTool) RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evudamage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	input := fs.String("file", "", "vehicle photo (JPEG, PNG, or WebP)")
	inputDir := fs.String("input-dir", "", "folder of vehicle photos (non-recursive)")
	output := fs.String("output", "", "output base name for --file (writes <name>.json and <name>-annotated.jpg to ~/evueditout)")
	conf := fs.Float64("conf", 0.25, "minimum detection confidence, 0.01 to 1")
	outputDir := fs.String("output-dir", "", "directory for the report and annotated image (default ~/evueditout; managed by the server in server jobs)")
	weights := fs.String("weights", "", "model weights file (default: EVU_DAMAGE_WEIGHTS or ~/.local/share/evuedit/damage-models/trained.pt)")
	fs.Usage = func() { printDamageHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	if (*input == "") == (*inputDir == "") {
		return errors.New("provide exactly one of --file or --input-dir")
	}
	if *input != "" && *output == "" {
		return errors.New("--output is required with --file")
	}
	if *inputDir != "" && *output != "" {
		return errors.New("--output is only supported with --file; folder outputs are named from their input files")
	}
	if *conf < 0.01 || *conf > 1 {
		return errors.New("--conf must be between 0.01 and 1")
	}

	// A planner or a quoted shell argument can leave a leading "~" unexpanded.
	*input, *inputDir, *outputDir, *weights = expandTilde(*input), expandTilde(*inputDir), expandTilde(*outputDir), expandTilde(*weights)
	files, bases, err := planDamageInputs(*input, *inputDir, *output)
	if err != nil {
		return err
	}
	outDir := strings.TrimSpace(*outputDir)
	if outDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		outDir = filepath.Join(home, "evueditout")
	}
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	for _, base := range bases {
		for _, name := range []string{base + ".json", base + "-annotated.jpg"} {
			if _, err := os.Lstat(filepath.Join(outDir, name)); err == nil {
				return fmt.Errorf("output %q already exists; choose another name or move it", name)
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	python, err := findDamagePython()
	if err != nil {
		return err
	}
	weightsPath, err := findDamageWeights(*weights)
	if err != nil {
		return err
	}

	stage, err := os.MkdirTemp("", "evudamage-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	scriptPath := filepath.Join(stage, "damage_infer.py")
	if err := os.WriteFile(scriptPath, damageInferScript, 0600); err != nil {
		return err
	}
	resultPath := filepath.Join(stage, "result.json")
	runArgs := []string{scriptPath, "--weights", weightsPath, "--conf", fmt.Sprint(*conf), "--out-dir", stage, "--result", resultPath}
	runArgs = append(runArgs, files...)
	cmd := exec.CommandContext(ctx, python, runArgs...)
	cmd.Stdout, cmd.Stderr = stderr, stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("damage detection failed: %w", err)
	}
	raw, err := os.ReadFile(resultPath)
	if err != nil {
		return errors.New("damage detection produced no result; check the diagnostics above and the model installation")
	}
	var result damageRunnerOutput
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("parse detection result: %w", err)
	}
	if len(result.Images) != len(files) {
		return fmt.Errorf("detection returned %d results for %d images", len(result.Images), len(files))
	}

	completed := 0
	for i, image := range result.Images {
		name := filepath.Base(files[i])
		if image.Error != "" {
			fmt.Fprintf(stderr, "Failed %s: %s\n", name, image.Error)
			continue
		}
		if err := writeDamageOutputs(outDir, bases[i], name, *conf, result.Model, image, stdout); err != nil {
			fmt.Fprintf(stderr, "Failed %s: %v\n", name, err)
			continue
		}
		completed++
	}
	if completed == 0 {
		return errors.New("no images were processed successfully")
	}
	if *inputDir != "" {
		fmt.Fprintf(stdout, "Processed %d of %d images\n", completed, len(files))
	}
	return nil
}

func writeDamageOutputs(outDir, base, source string, conf float64, model string, image damageRunnerImage, stdout io.Writer) error {
	if image.Annotated == "" {
		return errors.New("no annotated image was produced")
	}
	detections := append([]damageDetection{}, image.Detections...)
	sort.SliceStable(detections, func(a, b int) bool { return detections[a].Confidence > detections[b].Confidence })
	summary := map[string]int{}
	for _, d := range detections {
		summary[d.Class]++
	}
	annotatedName := base + "-annotated.jpg"
	report := damageReport{
		Version:             "1.0",
		Answer:              damageAnswer(summary, len(detections)),
		Source:              source,
		Model:               model,
		ConfidenceThreshold: conf,
		Image:               damageImageSize{Width: image.Width, Height: image.Height},
		Detections:          detections,
		Summary:             summary,
		AnnotatedImage:      annotatedName,
		RequiresHumanReview: true,
		Disclaimer:          damageDisclaimer,
	}
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	annotatedOut := filepath.Join(outDir, annotatedName)
	if err := copyFileExclusive(image.Annotated, annotatedOut); err != nil {
		return fmt.Errorf("save annotated image: %w", err)
	}
	jsonOut := filepath.Join(outDir, base+".json")
	f, err := os.OpenFile(jsonOut, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		os.Remove(annotatedOut)
		return fmt.Errorf("save report: %w", err)
	}
	_, werr := f.Write(append(encoded, '\n'))
	cerr := f.Close()
	if werr != nil || cerr != nil {
		os.Remove(annotatedOut)
		os.Remove(jsonOut)
		return fmt.Errorf("save report: %v", errors.Join(werr, cerr))
	}
	fmt.Fprintf(stdout, "%s: %s\n", source, describeDamage(summary, len(detections)))
	fmt.Fprintf(stdout, "Created %s\nCreated %s\n", jsonOut, annotatedOut)
	return nil
}

// damageAnswer is the short sentence shown as the job answer for a finished photo.
func damageAnswer(summary map[string]int, total int) string {
	if total == 0 {
		return "No visible damage was detected. Automated results need human review."
	}
	return fmt.Sprintf("Detected %d damage region(s): %s. Automated results need human review.", total, strings.Replace(describeDamage(summary, total), fmt.Sprintf("%d detection(s): ", total), "", 1))
}

// expandTilde turns a leading "~" or "~/" into the user's home directory. Other
// paths, including "~name", are returned unchanged.
func expandTilde(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~"))
}

// pinDamageRuntime records where the damage runtime and weights live under the
// real home directory. The server later points HOME at its data directory, which
// would otherwise hide them; explicit EVU_DAMAGE_* settings are left alone.
func pinDamageRuntime(home string) {
	base := filepath.Join(home, ".local", "share", "evuedit")
	if os.Getenv("EVU_DAMAGE_PYTHON") == "" && os.Getenv("EVU_DAMAGE_VENV") == "" {
		candidate := filepath.Join(base, "damage-venv", "bin", "python")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			_ = os.Setenv("EVU_DAMAGE_PYTHON", candidate)
		}
	}
	if os.Getenv("EVU_DAMAGE_WEIGHTS") == "" {
		candidate := filepath.Join(base, "damage-models", "trained.pt")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			_ = os.Setenv("EVU_DAMAGE_WEIGHTS", candidate)
		}
	}
}

// damageRuntimeAvailable reports whether this machine has the Python runtime and
// default model weights, so the server only advertises the module when it can run.
func damageRuntimeAvailable() bool {
	if _, err := findDamagePython(); err != nil {
		return false
	}
	_, err := findDamageWeights("")
	return err == nil
}

func describeDamage(summary map[string]int, total int) string {
	if total == 0 {
		return "no damage detected"
	}
	classes := make([]string, 0, len(summary))
	for class := range summary {
		classes = append(classes, class)
	}
	sort.Strings(classes)
	parts := make([]string, 0, len(classes))
	for _, class := range classes {
		parts = append(parts, fmt.Sprintf("%d %s", summary[class], class))
	}
	return fmt.Sprintf("%d detection(s): %s", total, strings.Join(parts, ", "))
}

// planDamageInputs returns the absolute input paths and the output base name for each.
func planDamageInputs(input, inputDir, output string) (files, bases []string, err error) {
	if input != "" {
		path, err := filepath.Abs(input)
		if err != nil {
			return nil, nil, err
		}
		if err := validateBackgroundRemovalInput(path); err != nil {
			return nil, nil, err
		}
		base := strings.TrimSuffix(output, ".json")
		if base == "" || filepath.Base(base) != base || strings.ContainsAny(base, `/\`) || base == "." || base == ".." {
			return nil, nil, errors.New("--output must be a plain name without directories; files are written to ~/evueditout")
		}
		return []string{path}, []string{base}, nil
	}
	dir, err := filepath.Abs(inputDir)
	if err != nil {
		return nil, nil, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("input folder: %w", err)
	}
	if !info.IsDir() {
		return nil, nil, errors.New("--input-dir must refer to a folder")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	names := []string{}
	for _, entry := range entries {
		if !entry.IsDir() && supportedImageExtension(strings.ToLower(filepath.Ext(entry.Name()))) {
			names = append(names, entry.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	if len(names) == 0 {
		return nil, nil, errors.New("input folder contains no supported JPEG, PNG, or WebP images")
	}
	seen := map[string]string{}
	for _, name := range names {
		base := strings.TrimSuffix(name, filepath.Ext(name)) + "-damage"
		if previous, ok := seen[strings.ToLower(base)]; ok {
			return nil, nil, fmt.Errorf("input files %q and %q would produce the same output %q", previous, name, base)
		}
		seen[strings.ToLower(base)] = name
		files = append(files, filepath.Join(dir, name))
		bases = append(bases, base)
	}
	return files, bases, nil
}

func findDamagePython() (string, error) {
	if override := strings.TrimSpace(os.Getenv("EVU_DAMAGE_PYTHON")); override != "" {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override, nil
		}
		return "", fmt.Errorf("EVU_DAMAGE_PYTHON %q is not an executable file", override)
	}
	candidates := []string{}
	if venv := strings.TrimSpace(os.Getenv("EVU_DAMAGE_VENV")); venv != "" {
		candidates = append(candidates, filepath.Join(venv, "bin", "python"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local", "share", "evuedit", "damage-venv", "bin", "python"))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", errors.New("the damage detection runtime was not found; install it with scripts/install-evudamage.sh")
}

func findDamageWeights(flagValue string) (string, error) {
	path := strings.TrimSpace(flagValue)
	if path == "" {
		path = strings.TrimSpace(os.Getenv("EVU_DAMAGE_WEIGHTS"))
	}
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, ".local", "share", "evuedit", "damage-models", "trained.pt")
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("model weights %q were not found; run scripts/install-evudamage.sh or pass --weights", path)
	}
	// A Git LFS pointer file is a ~130 byte text stub, not a real model.
	if info.Size() < 4096 {
		head, _ := os.ReadFile(path)
		if bytes.HasPrefix(head, []byte("version https://git-lfs")) {
			return "", fmt.Errorf("model weights %q is a Git LFS pointer, not the real model; download the actual trained.pt", path)
		}
	}
	return path, nil
}

func printDamageHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evudamage --file <photo> --output <name> [--conf 0.25] [--output-dir <dir>] [--weights <trained.pt>]")
	fmt.Fprintln(w, "       evuedit --module evudamage --input-dir <folder> [--conf 0.25]")
	fmt.Fprintln(w, "Detect visible vehicle body damage (dent, scratch, crack, shattered_glass, broken_lamp, flat_tire).")
	fmt.Fprintln(w, "Writes <name>.json and <name>-annotated.jpg under ~/evueditout. Results are assistive and need human review.")
	fmt.Fprintln(w, "Install the runtime and model with scripts/install-evudamage.sh.")
}
