package main

import (
	"context"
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

type backgroundRemovalTool struct{}

func (backgroundRemovalTool) Name() string { return "evubgrm" }
func (backgroundRemovalTool) Description() string {
	return "remove image backgrounds and export transparent PNG cutouts, for one image or a folder"
}

func (backgroundRemovalTool) Run(args []string, stdout, stderr io.Writer) error {
	return (backgroundRemovalTool{}).RunContext(context.Background(), args, stdout, stderr)
}

func (backgroundRemovalTool) RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evubgrm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	input := fs.String("file", "", "source image (JPEG, PNG, or WebP)")
	inputDir := fs.String("input-dir", "", "folder of source images (non-recursive)")
	output := fs.String("output", "", "PNG output filename (single-image mode; written to ~/evueditout)")
	model := fs.String("model", "birefnet-general", "local model: birefnet-general (default), birefnet-general-lite, u2net, or u2netp")
	alphaMatting := fs.Bool("alpha-matting", false, "refine soft edges with slower alpha matting")
	decontaminate := fs.Bool("decontaminate", true, "reduce background-color fringing around soft edges")
	fs.Usage = func() { printBackgroundRemovalHelp(stdout) }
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
	if !supportedBackgroundRemovalModel(*model) {
		return errors.New("--model must be birefnet-general, birefnet-general-lite, u2net, or u2netp")
	}
	if *input != "" && *output == "" {
		return errors.New("--output is required with --file")
	}
	if *inputDir != "" && *output != "" {
		return errors.New("--output is only supported with --file; folder outputs are named from their input files")
	}
	rembg, err := findRembg()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	outDir := filepath.Join(home, "evueditout")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	if *input != "" {
		return runBackgroundRemovalFile(ctx, rembg, outDir, *input, *output, *model, *alphaMatting, *decontaminate, stdout, stderr)
	}
	return runBackgroundRemovalFolder(ctx, rembg, outDir, *inputDir, *model, *alphaMatting, *decontaminate, stdout, stderr)
}

func supportedBackgroundRemovalModel(model string) bool {
	switch model {
	case "birefnet-general", "birefnet-general-lite", "u2net", "u2netp":
		return true
	default:
		return false
	}
}

func findRembg() (string, error) {
	if override := strings.TrimSpace(os.Getenv("EVU_REMBG_PATH")); override != "" {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override, nil
		}
		return "", fmt.Errorf("EVU_REMBG_PATH %q is not an executable file", override)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if venv := strings.TrimSpace(os.Getenv("EVU_REMBG_VENV")); venv != "" {
			candidate := filepath.Join(venv, "bin", "rembg")
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, nil
			}
		}
		venvRembg := filepath.Join(home, ".local", "share", "evuedit", "rembg-venv", "bin", "rembg")
		if info, err := os.Stat(venvRembg); err == nil && !info.IsDir() {
			return venvRembg, nil
		}
	}
	if rembg, err := exec.LookPath("rembg"); err == nil {
		return rembg, nil
	}
	return "", errors.New("rembg was not found; install it and download a model with scripts/install-evubgrm.sh")
}

func runBackgroundRemovalFile(ctx context.Context, rembg, outDir, input, output, model string, alphaMatting, decontaminate bool, stdout, stderr io.Writer) error {
	in, err := filepath.Abs(input)
	if err != nil {
		return err
	}
	if err := validateBackgroundRemovalInput(in); err != nil {
		return err
	}
	if filepath.Base(output) != output || strings.ContainsAny(output, `/\\`) || output == "." || output == ".." || strings.ToLower(filepath.Ext(output)) != ".png" {
		return errors.New("--output must be a PNG filename only; files are written to ~/evueditout")
	}
	out := filepath.Join(outDir, output)
	if filepath.Clean(in) == filepath.Clean(out) {
		return errors.New("input and output must be different paths")
	}
	if _, err := os.Lstat(out); err == nil {
		return fmt.Errorf("output %q already exists; choose another filename", output)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(outDir, ".evubgrm-*.png")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Remove(tmpPath); err != nil {
		return err
	}
	defer os.Remove(tmpPath)
	args := []string{"i", "--model", model}
	if alphaMatting {
		args = append(args, "--alpha-matting")
	} else if decontaminate {
		args = append(args, "--decontaminate")
	}
	args = append(args, in, tmpPath)
	cmd := exec.CommandContext(ctx, rembg, args...)
	configureRembgEnvironment(cmd)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("background removal failed: %w", err)
	}
	info, err := os.Stat(tmpPath)
	if err != nil || info.Size() == 0 {
		return errors.New("rembg completed without producing a PNG; check its diagnostics and model installation")
	}
	if err := os.Link(tmpPath, out); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("output %q already exists; choose another filename", output)
		}
		return fmt.Errorf("save output: %w", err)
	}
	fmt.Fprintf(stdout, "Created %s\n", out)
	return nil
}

func runBackgroundRemovalFolder(ctx context.Context, rembg, outDir, inputDir, model string, alphaMatting, decontaminate bool, stdout, stderr io.Writer) error {
	dir, err := filepath.Abs(inputDir)
	if err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("input folder: %w", err)
	}
	if !info.IsDir() {
		return errors.New("--input-dir must refer to a folder")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !supportedImageExtension(strings.ToLower(filepath.Ext(entry.Name()))) {
			continue
		}
		files = append(files, entry.Name())
	}
	sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i]) < strings.ToLower(files[j]) })
	if len(files) == 0 {
		return errors.New("input folder contains no supported JPEG, PNG, or WebP images")
	}
	outputs := make(map[string]string, len(files))
	seen := make(map[string]string, len(files))
	for _, name := range files {
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		outName := stem + "-cutout.png"
		if previous, ok := seen[strings.ToLower(outName)]; ok {
			return fmt.Errorf("input files %q and %q would produce the same output %q", previous, name, outName)
		}
		seen[strings.ToLower(outName)] = name
		out := filepath.Join(outDir, outName)
		if _, err := os.Lstat(out); err == nil {
			return fmt.Errorf("output %q already exists; move it or choose another input folder", outName)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		outputs[name] = out
	}
	stageRoot, err := os.MkdirTemp("", "evubgrm-batch-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageRoot)
	stageIn, stageOut := filepath.Join(stageRoot, "input"), filepath.Join(stageRoot, "output")
	if err := os.Mkdir(stageIn, 0700); err != nil {
		return err
	}
	if err := os.Mkdir(stageOut, 0700); err != nil {
		return err
	}
	for _, name := range files {
		if err := os.Symlink(filepath.Join(dir, name), filepath.Join(stageIn, name)); err != nil {
			return fmt.Errorf("prepare input %q: %w", name, err)
		}
	}
	args := []string{"p", "--model", model}
	if alphaMatting {
		args = append(args, "--alpha-matting")
	} else if decontaminate {
		args = append(args, "--decontaminate")
	}
	args = append(args, stageIn, stageOut)
	cmd := exec.CommandContext(ctx, rembg, args...)
	configureRembgEnvironment(cmd)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	commandErr := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	completed := 0
	for _, name := range files {
		stageName := strings.TrimSuffix(name, filepath.Ext(name)) + ".png"
		produced := filepath.Join(stageOut, stageName)
		info, err := os.Stat(produced)
		if err != nil || info.Size() == 0 {
			fmt.Fprintf(stderr, "Failed %s: rembg produced no output\n", name)
			continue
		}
		if err := copyFileExclusive(produced, outputs[name]); err != nil {
			fmt.Fprintf(stderr, "Failed %s: %v\n", name, err)
			continue
		}
		completed++
		fmt.Fprintf(stdout, "Created %s\n", outputs[name])
	}
	if commandErr != nil && completed == 0 {
		return fmt.Errorf("folder background removal failed: %w", commandErr)
	}
	if completed == 0 {
		return errors.New("rembg did not produce any cutouts")
	}
	fmt.Fprintf(stdout, "Processed %d of %d images\n", completed, len(files))
	return nil
}

func validateBackgroundRemovalInput(input string) error {
	if !supportedImageExtension(strings.ToLower(filepath.Ext(input))) {
		return fmt.Errorf("unsupported input image format %q; supported formats: .jpg, .jpeg, .png, .webp", filepath.Ext(input))
	}
	info, err := os.Stat(input)
	if err != nil {
		return fmt.Errorf("input image: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("input image must be a regular file")
	}
	return nil
}

func configureRembgEnvironment(cmd *exec.Cmd) {
	env := os.Environ()
	if os.Getenv("REMBG_HOME") == "" {
		modelHome := strings.TrimSpace(os.Getenv("EVU_REMBG_HOME"))
		if modelHome == "" {
			if home, err := os.UserHomeDir(); err == nil {
				modelHome = filepath.Join(home, ".local", "share", "evuedit", "rembg-models")
			}
		}
		if modelHome != "" {
			env = append(env, "REMBG_HOME="+modelHome)
		}
	}
	cmd.Env = env
}

func copyFileExclusive(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		os.Remove(destination)
		return copyErr
	}
	if closeErr != nil {
		os.Remove(destination)
		return closeErr
	}
	return nil
}

func printBackgroundRemovalHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: evuedit --module evubgrm --file <image> --output <cutout.png> [--model birefnet-general|birefnet-general-lite|u2net|u2netp]")
	fmt.Fprintln(w, "       evuedit --module evubgrm --input-dir <folder> [--model birefnet-general|birefnet-general-lite|u2net|u2netp]")
	fmt.Fprintln(w, "Remove image backgrounds locally and write transparent PNG files under ~/evueditout.")
	fmt.Fprintln(w, "Run scripts/install-evubgrm.sh to install the local runtime and download the default model.")
}
