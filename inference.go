package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed inference_capabilities.json
var inferenceRegistryFS embed.FS

const (
	defaultInferenceRegistry = "inference_capabilities.json"
	defaultInferenceRouter   = "https://router.huggingface.co"
)

type inferenceRegistry struct {
	Version      int                   `json:"version"`
	Capabilities []inferenceCapability `json:"capabilities"`
}

type inferenceCapability struct {
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	Task            string          `json:"task"`
	Provider        string          `json:"provider"`
	Model           string          `json:"model"`
	ProviderModelID string          `json:"providerModelID"`
	Enabled         bool            `json:"enabled"`
	Inputs          []string        `json:"inputs"`
	Settings        []string        `json:"settings"`
	Limits          inferenceLimits `json:"limits"`
	LicenseNotes    string          `json:"licenseNotes"`
	EstimatedCost   *float64        `json:"estimatedCostUSD"`
	// Video capabilities only.
	LoraWeights string `json:"loraWeights,omitempty"`
	TriggerWord string `json:"triggerWord,omitempty"`
	Resolution  string `json:"resolution,omitempty"`
}

type inferenceLimits struct {
	PromptCharacters  int   `json:"promptCharacters"`
	MaxTokens         int   `json:"maxTokens"`
	MaxInputBytes     int64 `json:"maxInputBytes"`
	MinDimension      int   `json:"minDimension"`
	MaxDimension      int   `json:"maxDimension"`
	DimensionMultiple int   `json:"dimensionMultiple"`
	MaxPixels         int   `json:"maxPixels"`
	MaxOutputBytes    int64 `json:"maxOutputBytes"`
	TimeoutSeconds    int   `json:"timeoutSeconds"`
	RetryUnavailable  int   `json:"retryUnavailable"`
}

type inferenceRequest struct {
	Prompt      string  `json:"prompt"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	Temperature float64 `json:"temperature,omitempty"`
	Image       []byte  `json:"-"`
	Duration    int     `json:"duration,omitempty"` // seconds, video only
}

type inferenceTextRequest struct {
	Prompt      string
	MaxTokens   int
	Temperature float64
	Image       []byte // set for image-to-text
}

type inferenceResult struct {
	Image        []byte
	ContentType  string
	Provider     string
	Model        string
	Duration     time.Duration
	RequestID    string
	EstimatedUSD *float64
	Text         string
	InputTokens  int64
	OutputTokens int64
}

type inferenceProvider interface {
	Generate(context.Context, inferenceCapability, inferenceRequest) (inferenceResult, error)
}

type huggingFaceInferenceProvider struct {
	client    *http.Client
	routerURL string
	// Test seams for the video queue.
	pollInterval  time.Duration
	allowVideoURL func(*url.URL) bool
}

type inferenceTool struct {
	provider inferenceProvider
}

type inferenceUsageHookKey struct{}

func (inferenceTool) Name() string { return "evuinference" }
func (inferenceTool) Description() string {
	return "generate images, edit input images, turn images into video, and generate long-form text through configured inference capabilities"
}
func (tool inferenceTool) Run(args []string, stdout, stderr io.Writer) error {
	return tool.RunContext(context.Background(), args, stdout, stderr)
}

func (tool inferenceTool) RunContext(parent context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("evuinference", flag.ContinueOnError)
	fs.SetOutput(stderr)
	prompt := fs.String("prompt", "", "image description or text-generation prompt")
	inputFile := fs.String("file", "", "source image for image_to_image or image_to_video")
	capabilityName := fs.String("capability", "generate_image", "configured inference capability")
	width := fs.Int("width", 1024, "output width (256-1024, multiple of 64)")
	height := fs.Int("height", 1024, "output height (256-1024, multiple of 64)")
	duration := fs.Int("duration", 0, "video length in seconds for image_to_video (4-15, default 5)")
	maxTokens := fs.Int("max-tokens", 8192, "maximum generated text tokens (1-8192)")
	output := fs.String("output", "", "output filename written under ~/evueditout")
	check := fs.Bool("check", false, "verify configured Hugging Face provider/model availability without generating output")
	fs.Usage = func() { printInferenceHelp(stdout) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(fs.Args(), " "))
	}
	registry, err := loadInferenceRegistry()
	if err != nil {
		return err
	}
	capability, ok := findInferenceCapability(registry, *capabilityName)
	if !ok || !capability.Enabled {
		return disabledCapabilityError(capability, *capabilityName, ok)
	}
	if *output == "" {
		if isTextTask(capability.Task) {
			*output = "generated-text.txt"
		} else if capability.Task == imageToVideoTask {
			*output = "generated-video.mp4"
		} else {
			*output = "generated-image.png"
		}
	}
	if *check {
		defaultOutput := "generated-image.png"
		if isTextTask(capability.Task) {
			defaultOutput = "generated-text.txt"
		} else if capability.Task == imageToVideoTask {
			defaultOutput = "generated-video.mp4"
		}
		if *duration != 0 || strings.TrimSpace(*prompt) != "" || *width != 1024 || *height != 1024 || *maxTokens != 8192 || *output != defaultOutput {
			return errors.New("--check cannot be combined with generation options")
		}
		if err := verifyHuggingFaceProviderMapping(parent, capability); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Inference capability ready: %s provider=%s model=%s route=%s\n", capability.Name, capability.Provider, capability.Model, capability.ProviderModelID)
		return nil
	}
	if capability.Task == imageToTextTask {
		if strings.TrimSpace(*inputFile) == "" {
			return fmt.Errorf("--file is required for the %s capability", capability.Name)
		}
		image, err := readInputImage(*inputFile, capability.Limits.MaxInputBytes)
		if err != nil {
			return err
		}
		return tool.runText(parent, capability, inferenceTextRequest{Prompt: *prompt, MaxTokens: *maxTokens, Image: image}, *output, stdout)
	}
	if capability.Task == "text-generation" {
		if *inputFile != "" {
			return errors.New("--file is not supported for text generation; use the read_image capability")
		}
		return tool.runText(parent, capability, inferenceTextRequest{Prompt: *prompt, MaxTokens: *maxTokens}, *output, stdout)
	}
	request := inferenceRequest{Prompt: *prompt, Width: *width, Height: *height, Duration: *duration}
	if *duration != 0 && capability.Task != imageToVideoTask {
		return errors.New("--duration is supported only for the image_to_video capability")
	}
	if capability.Task == "image-to-image" || capability.Task == imageToVideoTask {
		if strings.TrimSpace(*inputFile) == "" {
			return fmt.Errorf("--file is required for the %s capability", capability.Name)
		}
		request.Image, err = readInputImage(*inputFile, capability.Limits.MaxInputBytes)
		if err != nil {
			return err
		}
	} else if *inputFile != "" {
		return errors.New("--file is supported only for the image_to_image and image_to_video capabilities")
	}
	if err := validateInferenceRequest(capability, request); err != nil {
		return err
	}
	wantExtension, kind := ".png", "PNG"
	if capability.Task == imageToVideoTask {
		wantExtension, kind = ".mp4", "MP4"
	}
	if !safeInferenceFilename(*output) || strings.ToLower(filepath.Ext(*output)) != wantExtension {
		return fmt.Errorf("--output must be a %s filename only", kind)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}
	outputDir := filepath.Join(home, "evueditout")
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	outputPath := filepath.Join(outputDir, *output)
	if _, err := os.Stat(outputPath); err == nil {
		return fmt.Errorf("output file already exists: %s", *output)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	provider := tool.provider
	if provider == nil {
		provider, err = configuredInferenceProvider(capability)
		if err != nil {
			return err
		}
	}
	started := time.Now()
	fmt.Fprintf(stdout, "Inference started: capability=%s provider=%s model=%s\n", capability.Name, capability.Provider, capability.Model)
	result, err := provider.Generate(parent, capability, request)
	if hook, ok := parent.Value(inferenceUsageHookKey{}).(func(string, int64, int64)); ok {
		hook(capability.Task, result.InputTokens, result.OutputTokens)
	}
	elapsed := time.Since(started)
	if err != nil {
		fmt.Fprintf(stdout, "Inference failed: capability=%s provider=%s model=%s duration=%s cost=not-reported\n", capability.Name, capability.Provider, capability.Model, elapsed.Round(time.Millisecond))
		return err
	}
	if int64(len(result.Image)) > capability.Limits.MaxOutputBytes {
		return fmt.Errorf("inference output exceeds the configured %d-byte limit", capability.Limits.MaxOutputBytes)
	}
	pngData := result.Image // MP4 bytes for video, already checked by the provider
	if capability.Task != imageToVideoTask {
		if pngData, err = normalizePNG(result.Image, capability.Limits.MaxDimension); err != nil {
			return err
		}
	}
	if int64(len(pngData)) > capability.Limits.MaxOutputBytes {
		return fmt.Errorf("inference output exceeds the configured %d-byte limit", capability.Limits.MaxOutputBytes)
	}
	file, err := os.OpenFile(outputPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("output file already exists: %s", *output)
		}
		return fmt.Errorf("create output file: %w", err)
	}
	if _, err := file.Write(pngData); err != nil {
		file.Close()
		os.Remove(outputPath)
		return fmt.Errorf("write output image: %w", err)
	}
	if err := file.Close(); err != nil {
		os.Remove(outputPath)
		return fmt.Errorf("close output image: %w", err)
	}
	label := "image"
	if capability.Task == imageToVideoTask {
		label = "video"
	}
	fmt.Fprintf(stdout, "Generated %s: %s\nInference completed: capability=%s provider=%s model=%s duration=%s %s request_id=%s\n", label, outputPath, capability.Name, result.Provider, result.Model, elapsed.Round(time.Millisecond), inferenceCostLabel(result.EstimatedUSD), result.RequestID)
	return nil
}

func inferenceCostLabel(estimatedUSD *float64) string {
	if estimatedUSD == nil {
		return "cost=not-reported"
	}
	return fmt.Sprintf("estimated_cost_usd=%.6f", *estimatedUSD)
}

func (tool inferenceTool) runText(parent context.Context, capability inferenceCapability, request inferenceTextRequest, output string, stdout io.Writer) error {
	if strings.TrimSpace(request.Prompt) == "" || len([]rune(request.Prompt)) > capability.Limits.PromptCharacters {
		return fmt.Errorf("prompt must be non-empty and at most %d characters", capability.Limits.PromptCharacters)
	}
	if request.MaxTokens < 1 || request.MaxTokens > capability.Limits.MaxTokens {
		return fmt.Errorf("max_tokens must be between 1 and %d", capability.Limits.MaxTokens)
	}
	if !safeInferenceFilename(output) || strings.ToLower(filepath.Ext(output)) != ".txt" {
		return errors.New("--output must be a .txt filename only")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}
	outputDir := filepath.Join(home, "evueditout")
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	outputPath := filepath.Join(outputDir, output)
	if _, err := os.Stat(outputPath); err == nil {
		return fmt.Errorf("output file already exists: %s", output)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	provider := tool.provider
	if provider == nil {
		provider, err = configuredInferenceProvider(capability)
		if err != nil {
			return err
		}
	}
	started := time.Now()
	fmt.Fprintf(stdout, "Inference started: capability=%s provider=%s model=%s\n", capability.Name, capability.Provider, capability.Model)
	result, err := provider.Generate(parent, capability, inferenceRequest{Prompt: request.Prompt, Width: request.MaxTokens, Image: request.Image})
	if hook, ok := parent.Value(inferenceUsageHookKey{}).(func(string, int64, int64)); ok {
		hook(capability.Task, result.InputTokens, result.OutputTokens)
	}
	duration := time.Since(started)
	if err != nil {
		fmt.Fprintf(stdout, "Inference failed: capability=%s provider=%s model=%s duration=%s cost=not-reported\n", capability.Name, capability.Provider, capability.Model, duration.Round(time.Millisecond))
		return err
	}
	if int64(len(result.Text)) > capability.Limits.MaxOutputBytes {
		return fmt.Errorf("inference output exceeds the configured %d-byte limit", capability.Limits.MaxOutputBytes)
	}
	file, err := os.OpenFile(outputPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create output file: %w", err)
	}
	if _, err := io.WriteString(file, result.Text); err != nil {
		file.Close()
		os.Remove(outputPath)
		return fmt.Errorf("write generated text: %w", err)
	}
	if err := file.Close(); err != nil {
		os.Remove(outputPath)
		return fmt.Errorf("close output file: %w", err)
	}
	fmt.Fprintf(stdout, "Generated text: %s\nInference completed: capability=%s provider=%s model=%s duration=%s %s request_id=%s\n", outputPath, capability.Name, result.Provider, result.Model, duration.Round(time.Millisecond), inferenceCostLabel(result.EstimatedUSD), result.RequestID)
	rawData := parseRawOutput(result.Text)
	return json.NewEncoder(stdout).Encode(map[string]any{
		"answer":     humanReadableOutput(rawData, result.Text),
		"rawData":    rawData,
		"outputPath": outputPath,
	})
}

func loadInferenceRegistry() (inferenceRegistry, error) {
	registryPath := strings.TrimSpace(os.Getenv("EVUEDIT_INFERENCE_REGISTRY"))
	var data []byte
	var err error
	if registryPath != "" {
		data, err = os.ReadFile(registryPath)
	} else {
		data, err = inferenceRegistryFS.ReadFile(defaultInferenceRegistry)
	}
	if err != nil {
		return inferenceRegistry{}, fmt.Errorf("read inference registry: %w", err)
	}
	var registry inferenceRegistry
	if err := json.Unmarshal(data, &registry); err != nil {
		return registry, fmt.Errorf("parse inference registry: %w", err)
	}
	if registry.Version != 1 || len(registry.Capabilities) == 0 {
		return registry, errors.New("inference registry must have version 1 and at least one capability")
	}
	if err := applyCapabilityOptIn(&registry); err != nil {
		return registry, err
	}
	seen := make(map[string]bool, len(registry.Capabilities))
	for _, capability := range registry.Capabilities {
		if err := validateInferenceCapability(capability); err != nil {
			return registry, fmt.Errorf("invalid inference capability %q: %w", capability.Name, err)
		}
		if seen[capability.Name] {
			return registry, fmt.Errorf("duplicate inference capability %q", capability.Name)
		}
		seen[capability.Name] = true
	}
	return registry, nil
}

// baseModelID drops the router's provider choice, such as ":cheapest", from a text model.
func baseModelID(capability inferenceCapability) string {
	if isTextTask(capability.Task) {
		for _, policy := range []string{":cheapest", ":fastest", ":preferred"} {
			if model, found := strings.CutSuffix(capability.Model, policy); found {
				return model
			}
		}
	}
	return capability.Model
}

const imageToTextTask = "image-to-text"

// isTextTask reports whether a capability answers with text from a chat completion.
func isTextTask(task string) bool {
	return task == "text-generation" || task == imageToTextTask
}

func readInputImage(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("inspect input image: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("--file must be a regular image file")
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("input image exceeds the configured %d-byte limit", maxBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read input image: %w", err)
	}
	mediaType := http.DetectContentType(data)
	if mediaType != "image/png" && mediaType != "image/jpeg" && mediaType != "image/webp" {
		return nil, fmt.Errorf("unsupported input image type %q; use PNG, JPEG, or WebP", mediaType)
	}
	return data, nil
}

// optInVariable lists capabilities to switch on without editing the registry.
const optInVariable = "EVUEDIT_ENABLE_CAPABILITIES"

// applyCapabilityOptIn enables the capabilities named in EVUEDIT_ENABLE_CAPABILITIES.
// It only switches on entries that already exist, so it cannot add a model or route.
func applyCapabilityOptIn(registry *inferenceRegistry) error {
	for _, name := range strings.Split(os.Getenv(optInVariable), ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		found := false
		for i := range registry.Capabilities {
			if registry.Capabilities[i].Name == name {
				registry.Capabilities[i].Enabled = true
				found = true
			}
		}
		if !found {
			return fmt.Errorf("%s names unknown inference capability %q", optInVariable, name)
		}
	}
	return nil
}

// disabledCapabilityError says how to switch a disabled capability on.
func disabledCapabilityError(capability inferenceCapability, name string, known bool) error {
	if !known {
		return fmt.Errorf("inference capability %s is disabled or unavailable", name)
	}
	return fmt.Errorf("inference capability %s is disabled. Read its license notes first: %s To enable it, set %s=%s", name, capability.LicenseNotes, optInVariable, name)
}

var inferenceIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]{2,255}$`)

func validateInferenceCapability(capability inferenceCapability) error {
	if strings.TrimSpace(capability.Name) == "" || strings.TrimSpace(capability.Description) == "" || capability.Task == "" || capability.Provider == "" {
		return errors.New("name, description, task, and provider are required")
	}
	if capability.Provider != "fal-ai" && capability.Provider != "huggingface" {
		return fmt.Errorf("provider %q has no configured adapter", capability.Provider)
	}
	if model := baseModelID(capability); !inferenceIDPattern.MatchString(model) || !strings.Contains(model, "/") {
		return errors.New("model must be a Hugging Face model ID, not a URL or free-form endpoint")
	}
	if capability.Task == "text-to-image" {
		if capability.Provider != "fal-ai" || !inferenceIDPattern.MatchString(capability.ProviderModelID) || !strings.HasPrefix(capability.ProviderModelID, "fal-ai/") {
			return errors.New("text-to-image capabilities require a valid fal-ai provider route")
		}
	} else if capability.Task == "image-to-image" {
		if capability.Provider != "fal-ai" || !inferenceIDPattern.MatchString(capability.ProviderModelID) || capability.Limits.MaxInputBytes < 1 {
			return errors.New("image-to-image capabilities require a valid fal-ai provider route and input size limit")
		}
	} else if capability.Task == imageToVideoTask {
		if capability.Provider != "fal-ai" || !inferenceIDPattern.MatchString(capability.ProviderModelID) || capability.Limits.MaxInputBytes < 1 {
			return errors.New("image-to-video capabilities require a valid fal-ai provider route and input size limit")
		}
		if capability.LoraWeights != "" && (!inferenceIDPattern.MatchString(capability.LoraWeights) || strings.Contains(capability.LoraWeights, "/") || strings.Contains(capability.LoraWeights, "..")) {
			return errors.New("loraWeights must be a file name in the model repository")
		}
	} else if isTextTask(capability.Task) {
		if capability.Task == imageToTextTask && capability.Limits.MaxInputBytes < 1 {
			return errors.New("image-to-text capability requires an input size limit")
		}
		if capability.Provider != "huggingface" || capability.ProviderModelID != capability.Model || capability.Limits.PromptCharacters < 1 || capability.Limits.MaxTokens < 1 || capability.Limits.MaxOutputBytes < 1 || capability.Limits.TimeoutSeconds < 1 || capability.Limits.TimeoutSeconds > 600 || capability.Limits.RetryUnavailable < 0 || capability.Limits.RetryUnavailable > 2 {
			return errors.New("text-generation capability requires Hugging Face chat completion settings and valid limits")
		}
		return nil
	} else {
		return fmt.Errorf("unsupported task %q", capability.Task)
	}
	for _, id := range []string{capability.Model, capability.ProviderModelID} {
		for _, segment := range strings.Split(id, "/") {
			if segment == "" || segment == "." || segment == ".." {
				return errors.New("model IDs must not contain empty or traversal path segments")
			}
		}
	}
	limits := capability.Limits
	if capability.Task == imageToVideoTask {
		if limits.PromptCharacters < 1 || limits.MaxOutputBytes < 1 || limits.TimeoutSeconds < 1 || limits.TimeoutSeconds > 1800 {
			return errors.New("image-to-video capability has invalid limits")
		}
		return nil
	}
	if limits.PromptCharacters < 1 || limits.MinDimension < 1 || limits.MaxDimension < limits.MinDimension || limits.DimensionMultiple < 1 || limits.MaxPixels < 1 || limits.MaxOutputBytes < 1 || limits.TimeoutSeconds < 1 || limits.TimeoutSeconds > 600 || limits.RetryUnavailable < 0 || limits.RetryUnavailable > 2 {
		return errors.New("unsupported task or invalid limits")
	}
	return nil
}

func findInferenceCapability(registry inferenceRegistry, name string) (inferenceCapability, bool) {
	for _, capability := range registry.Capabilities {
		if capability.Name == name {
			return capability, true
		}
	}
	return inferenceCapability{}, false
}

func inferenceCapabilityEnabled(name string) (bool, error) {
	registry, err := loadInferenceRegistry()
	if err != nil {
		return false, err
	}
	capability, exists := findInferenceCapability(registry, name)
	return exists && capability.Enabled && strings.TrimSpace(os.Getenv("HF_TOKEN")) != "", nil
}

func anyInferenceCapabilityEnabled() (bool, error) {
	registry, err := loadInferenceRegistry()
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(os.Getenv("HF_TOKEN")) == "" {
		return false, nil
	}
	for _, capability := range registry.Capabilities {
		if capability.Enabled {
			return true, nil
		}
	}
	return false, nil
}

func validateInferenceRequest(capability inferenceCapability, request inferenceRequest) error {
	if strings.TrimSpace(request.Prompt) == "" || len([]rune(request.Prompt)) > capability.Limits.PromptCharacters {
		return fmt.Errorf("prompt must be non-empty and at most %d characters", capability.Limits.PromptCharacters)
	}
	if isTextTask(capability.Task) {
		if request.Width < 1 || request.Width > capability.Limits.MaxTokens {
			return fmt.Errorf("max_tokens must be between 1 and %d", capability.Limits.MaxTokens)
		}
		return nil
	}
	if capability.Task == imageToVideoTask && request.Duration != 0 && (request.Duration < minVideoDuration || request.Duration > maxVideoDuration) {
		return fmt.Errorf("duration must be between %d and %d seconds", minVideoDuration, maxVideoDuration)
	}
	if capability.Task == "image-to-image" || capability.Task == imageToVideoTask {
		if len(request.Image) == 0 {
			return fmt.Errorf("an input image is required for %s inference", capability.Task)
		}
		if int64(len(request.Image)) > capability.Limits.MaxInputBytes {
			return fmt.Errorf("input image exceeds the configured %d-byte limit", capability.Limits.MaxInputBytes)
		}
		return nil
	}
	for label, dimension := range map[string]int{"width": request.Width, "height": request.Height} {
		if dimension < capability.Limits.MinDimension || dimension > capability.Limits.MaxDimension || dimension%capability.Limits.DimensionMultiple != 0 {
			return fmt.Errorf("%s must be between %d and %d and divisible by %d", label, capability.Limits.MinDimension, capability.Limits.MaxDimension, capability.Limits.DimensionMultiple)
		}
	}
	if request.Width > capability.Limits.MaxPixels/request.Height {
		return fmt.Errorf("requested dimensions exceed the configured %d-pixel limit", capability.Limits.MaxPixels)
	}
	return nil
}

func configuredInferenceProvider(capability inferenceCapability) (inferenceProvider, error) {
	token := strings.TrimSpace(os.Getenv("HF_TOKEN"))
	if token == "" {
		return nil, errors.New("HF_TOKEN is required for the configured Hugging Face inference provider")
	}
	return huggingFaceInferenceProvider{
		client: &http.Client{
			Timeout: time.Duration(capability.Limits.TimeoutSeconds) * time.Second,
			CheckRedirect: func(request *http.Request, _ []*http.Request) error {
				if request.URL.Scheme != "https" || request.URL.Hostname() != "router.huggingface.co" {
					return errors.New("Hugging Face inference redirect is not allowed")
				}
				return nil
			},
		},
		routerURL: defaultInferenceRouter,
	}, nil
}

func verifyHuggingFaceProviderMapping(parent context.Context, capability inferenceCapability) error {
	if strings.TrimSpace(os.Getenv("HF_TOKEN")) == "" {
		return errors.New("HF_TOKEN is required to verify the configured Hugging Face provider/model mapping")
	}
	return verifyHuggingFaceProviderMappingAt(parent, capability, "https://huggingface.co", &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(request *http.Request, _ []*http.Request) error {
			if request.URL.Scheme != "https" || request.URL.Hostname() != "huggingface.co" {
				return errors.New("Hugging Face model metadata redirect is not allowed")
			}
			return nil
		},
	})
}

func verifyHuggingFaceProviderMappingAt(parent context.Context, capability inferenceCapability, hubURL string, client *http.Client) error {
	if client == nil {
		client = http.DefaultClient
	}
	query := url.Values{"expand[]": {"inferenceProviderMapping"}}
	endpoint := strings.TrimRight(hubURL, "/") + "/api/models/" + baseModelID(capability) + "?" + query.Encode()
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("create Hugging Face model check: %w", err)
	}
	if token := strings.TrimSpace(os.Getenv("HF_TOKEN")); token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("check Hugging Face model availability: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("read Hugging Face model metadata: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Hugging Face model metadata returned %s: %s", response.Status, strings.TrimSpace(string(data)))
	}
	var metadata struct {
		InferenceProviderMapping map[string]struct {
			Status     string `json:"status"`
			ProviderID string `json:"providerId"`
		} `json:"inferenceProviderMapping"`
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return fmt.Errorf("parse Hugging Face model metadata: %w", err)
	}
	if capability.Provider == "huggingface" {
		for _, candidate := range metadata.InferenceProviderMapping {
			if candidate.Status == "live" {
				return nil
			}
		}
		return fmt.Errorf("model %q has no live Hugging Face inference provider", capability.Model)
	}
	mapping, exists := metadata.InferenceProviderMapping[capability.Provider]
	if !exists {
		return fmt.Errorf("model %q is not currently listed for provider %q", capability.Model, capability.Provider)
	}
	if mapping.Status != "live" {
		return fmt.Errorf("model %q provider %q status is %q, expected live", capability.Model, capability.Provider, mapping.Status)
	}
	if mapping.ProviderID != capability.ProviderModelID {
		return fmt.Errorf("configured route %q does not match Hugging Face provider route %q for model %q", capability.ProviderModelID, mapping.ProviderID, capability.Model)
	}
	return nil
}

func (provider huggingFaceInferenceProvider) Generate(parent context.Context, capability inferenceCapability, request inferenceRequest) (inferenceResult, error) {
	if isTextTask(capability.Task) {
		return provider.generateText(parent, capability, inferenceTextRequest{Prompt: request.Prompt, MaxTokens: request.Width, Temperature: request.Temperature, Image: request.Image})
	}
	if capability.Task == imageToVideoTask {
		return provider.generateVideo(parent, capability, request)
	}
	if provider.client == nil {
		provider.client = http.DefaultClient
	}
	router := strings.TrimRight(provider.routerURL, "/")
	endpoint := router + "/" + url.PathEscape(capability.Provider) + "/" + strings.TrimLeft(capability.ProviderModelID, "/")
	providerRequest := map[string]any{
		"prompt":                request.Prompt,
		"image_size":            map[string]int{"width": request.Width, "height": request.Height},
		"num_inference_steps":   4,
		"num_images":            1,
		"enable_safety_checker": true,
		"output_format":         "png",
		"sync_mode":             true,
	}
	if capability.Task == "image-to-image" {
		providerRequest = map[string]any{
			"prompt":                request.Prompt,
			"image_urls":            []string{"data:" + http.DetectContentType(request.Image) + ";base64," + base64.StdEncoding.EncodeToString(request.Image)},
			"num_images":            1,
			"enable_safety_checker": true,
			"output_format":         "png",
			"sync_mode":             true,
		}
	}
	requestBody, err := json.Marshal(providerRequest)
	if err != nil {
		return inferenceResult{}, fmt.Errorf("encode inference request: %w", err)
	}
	started := time.Now()
	var response *http.Response
	var responseCancel context.CancelFunc
	for attempt := 0; attempt <= capability.Limits.RetryUnavailable; attempt++ {
		ctx, cancel := context.WithTimeout(parent, time.Duration(capability.Limits.TimeoutSeconds)*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(requestBody))
		if err != nil {
			cancel()
			return inferenceResult{}, fmt.Errorf("create Hugging Face request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(os.Getenv("HF_TOKEN")))
		req.Header.Set("Content-Type", "application/json")
		response, err = provider.client.Do(req)
		if err != nil {
			cancel()
			return inferenceResult{}, fmt.Errorf("call Hugging Face Inference Provider %s: %w", capability.Provider, err)
		}
		if response.StatusCode != http.StatusServiceUnavailable || attempt >= capability.Limits.RetryUnavailable {
			responseCancel = cancel
			break
		}
		io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		response.Body.Close()
		cancel()
		select {
		case <-parent.Done():
			return inferenceResult{}, parent.Err()
		case <-time.After(time.Duration(attempt+1) * time.Second):
		}
	}
	defer responseCancel()
	defer response.Body.Close()
	responseData, err := io.ReadAll(io.LimitReader(response.Body, capability.Limits.MaxOutputBytes+(4<<20)))
	if err != nil {
		return inferenceResult{}, fmt.Errorf("read Hugging Face inference response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message := strings.TrimSpace(string(responseData))
		if len(message) > 2048 {
			message = message[:2048]
		}
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return inferenceResult{}, fmt.Errorf("Hugging Face returned %s; check HF_TOKEN, provider permissions, and model access: %s", response.Status, message)
		}
		return inferenceResult{}, fmt.Errorf("Hugging Face provider returned %s: %s", response.Status, message)
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
	var imageData []byte
	if strings.HasPrefix(contentType, "image/") {
		imageData = responseData
	} else {
		imageData, err = extractProviderImage(responseData, capability.Limits.MaxOutputBytes)
		if err != nil {
			return inferenceResult{}, err
		}
		contentType = "image/png"
	}
	if int64(len(imageData)) > capability.Limits.MaxOutputBytes {
		return inferenceResult{}, fmt.Errorf("provider image exceeds the configured %d-byte limit", capability.Limits.MaxOutputBytes)
	}
	return inferenceResult{Image: imageData, ContentType: contentType, Provider: capability.Provider, Model: capability.Model, Duration: time.Since(started), RequestID: response.Header.Get("x-request-id"), EstimatedUSD: capability.EstimatedCost}, nil
}

// chatContent is the prompt alone, or the prompt followed by the photo to read.
func chatContent(request inferenceTextRequest) any {
	if len(request.Image) == 0 {
		return request.Prompt
	}
	dataURL := "data:" + http.DetectContentType(request.Image) + ";base64," + base64.StdEncoding.EncodeToString(request.Image)
	return []map[string]any{
		{"type": "text", "text": request.Prompt},
		{"type": "image_url", "image_url": map[string]string{"url": dataURL}},
	}
}

func (provider huggingFaceInferenceProvider) generateText(parent context.Context, capability inferenceCapability, request inferenceTextRequest) (inferenceResult, error) {
	if provider.client == nil {
		provider.client = http.DefaultClient
	}
	requestFields := map[string]any{
		"model":      capability.Model,
		"messages":   []map[string]any{{"role": "user", "content": chatContent(request)}},
		"max_tokens": request.MaxTokens,
	}
	if request.Temperature > 0 {
		requestFields["temperature"] = request.Temperature
	}
	requestBody, err := json.Marshal(requestFields)
	if err != nil {
		return inferenceResult{}, fmt.Errorf("encode chat completion request: %w", err)
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(capability.Limits.TimeoutSeconds)*time.Second)
	defer cancel()
	endpoint := strings.TrimRight(provider.routerURL, "/") + "/v1/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(requestBody))
	if err != nil {
		return inferenceResult{}, fmt.Errorf("create Hugging Face chat completion request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(os.Getenv("HF_TOKEN")))
	req.Header.Set("Content-Type", "application/json")
	started := time.Now()
	response, err := provider.client.Do(req)
	if err != nil {
		return inferenceResult{}, fmt.Errorf("call Hugging Face chat completion: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, capability.Limits.MaxOutputBytes+(64<<10)))
	if err != nil {
		return inferenceResult{}, fmt.Errorf("read Hugging Face chat completion: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message := strings.TrimSpace(string(data))
		if len(message) > 2048 {
			message = message[:2048]
		}
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return inferenceResult{}, fmt.Errorf("Hugging Face returned %s; check HF_TOKEN, Inference Providers permissions, and model access: %s", response.Status, message)
		}
		return inferenceResult{}, fmt.Errorf("Hugging Face chat completion returned %s: %s", response.Status, message)
	}
	var completion struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &completion); err != nil {
		return inferenceResult{}, fmt.Errorf("parse Hugging Face chat completion: %w", err)
	}
	if len(completion.Choices) == 0 || strings.TrimSpace(completion.Choices[0].Message.Content) == "" {
		return inferenceResult{}, errors.New("Hugging Face chat completion returned no text")
	}
	text := completion.Choices[0].Message.Content
	if int64(len(text)) > capability.Limits.MaxOutputBytes {
		return inferenceResult{}, fmt.Errorf("generated text exceeds the configured %d-byte limit", capability.Limits.MaxOutputBytes)
	}
	return inferenceResult{Text: text, Provider: capability.Provider, Model: capability.Model, Duration: time.Since(started), RequestID: response.Header.Get("x-request-id"), EstimatedUSD: capability.EstimatedCost, InputTokens: completion.Usage.PromptTokens, OutputTokens: completion.Usage.CompletionTokens}, nil
}

func extractProviderImage(data []byte, maxBytes int64) ([]byte, error) {
	var payload struct {
		Images []struct {
			URL string `json:"url"`
		} `json:"images"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("Hugging Face provider returned neither image bytes nor a valid image response: %w", err)
	}
	if len(payload.Images) == 0 || strings.TrimSpace(payload.Images[0].URL) == "" {
		return nil, errors.New("Hugging Face provider response did not include an image")
	}
	imageURL := payload.Images[0].URL
	if strings.HasPrefix(imageURL, "data:image/") {
		parts := strings.SplitN(imageURL, ",", 2)
		if len(parts) != 2 || !strings.HasSuffix(strings.ToLower(parts[0]), ";base64") {
			return nil, errors.New("Hugging Face provider returned an invalid image data URL")
		}
		decoded, err := base64.StdEncoding.DecodeString(parts[1])
		if err != nil {
			return nil, fmt.Errorf("decode generated image data URL: %w", err)
		}
		if int64(len(decoded)) > maxBytes {
			return nil, fmt.Errorf("provider image exceeds the configured %d-byte limit", maxBytes)
		}
		return decoded, nil
	}
	parsed, err := url.Parse(imageURL)
	if err != nil || parsed.Scheme != "https" || !allowedInferenceImageHost(strings.ToLower(parsed.Hostname())) {
		return nil, errors.New("Hugging Face provider returned an untrusted image URL")
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || !allowedInferenceImageHost(strings.ToLower(req.URL.Hostname())) {
			return errors.New("provider image redirect is not allowed")
		}
		if len(via) >= 3 {
			return errors.New("too many provider image redirects")
		}
		return nil
	}}
	response, err := client.Get(imageURL)
	if err != nil {
		return nil, fmt.Errorf("download generated image: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("download generated image returned %s", response.Status)
	}
	decoded, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read generated image: %w", err)
	}
	if int64(len(decoded)) > maxBytes {
		return nil, fmt.Errorf("provider image exceeds the configured %d-byte limit", maxBytes)
	}
	return decoded, nil
}

func allowedInferenceImageHost(host string) bool {
	switch host {
	case "fal.media", "v3.fal.media", "storage.googleapis.com":
		return true
	default:
		return false
	}
}

// normalizePNG rejects images over maxSide, which is 2048 when a capability sets no larger one.
func normalizePNG(data []byte, maxSide int) ([]byte, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("provider did not return a supported image: %w", err)
	}
	if config.Width < 1 || config.Height < 1 || config.Width > max(maxSide, 2048) || config.Height > max(maxSide, 2048) {
		return nil, errors.New("provider image dimensions are outside the supported output range")
	}
	if format == "png" {
		return data, nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode provider image: %w", err)
	}
	var output bytes.Buffer
	if err := png.Encode(&output, decoded); err != nil {
		return nil, fmt.Errorf("encode generated PNG: %w", err)
	}
	return output.Bytes(), nil
}

func safeInferenceFilename(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name && !strings.ContainsAny(name, `/\\`)
}

func printInferenceHelp(w io.Writer) {
	fmt.Fprintln(w, "Run an enabled image, video, or text-generation inference capability.")
	fmt.Fprintln(w, "Usage: evuedit --module evuinference --prompt <description> [--capability generate_image|image_to_image|generate_text] [image or text settings]")
	fmt.Fprintln(w, "       evuedit --module evuinference --capability generate_text --prompt <text> [--max-tokens 8192] [--output generated-text.txt]")
	fmt.Fprintln(w, "       evuedit --module evuinference --capability read_image --file <photo> --prompt <question> [--output answer.txt]")
	fmt.Fprintln(w, "       evuedit --module evuinference --capability image_to_image --file <image> --prompt <edit instruction> [--output edited-image.png]")
	fmt.Fprintln(w, "       evuedit --module evuinference --capability image_to_video --file <image> --prompt <motion> [--duration 5] [--output video.mp4]")
	fmt.Fprintln(w, "       evuedit --module evuinference --check")
	fmt.Fprintln(w, "image_to_video is off by default because of its model license; enable it with EVUEDIT_ENABLE_CAPABILITIES=image_to_video.")
	fmt.Fprintln(w, "The provider and model are selected by the server-side inference registry. Outputs are written to ~/evueditout.")
}
