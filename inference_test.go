package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type stubInferenceProvider struct {
	request inferenceRequest
	image   []byte
}

func newInferenceTestServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on loopback: %v", err)
	}
	server := &httptest.Server{
		Config:   &http.Server{Handler: handler},
		Listener: listener,
		URL:      "http://" + listener.Addr().String(),
	}
	server.Start()
	t.Cleanup(server.Close)
	return server
}

func (provider *stubInferenceProvider) Generate(_ context.Context, _ inferenceCapability, request inferenceRequest) (inferenceResult, error) {
	provider.request = request
	return inferenceResult{Image: provider.image, ContentType: "image/png", Provider: "test-provider", Model: "test-model"}, nil
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	imageData := image.NewRGBA(image.Rect(0, 0, 2, 2))
	imageData.Set(0, 0, color.RGBA{R: 20, G: 40, B: 60, A: 255})
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, imageData); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestInferenceRegistryAndInputLimits(t *testing.T) {
	registry, err := loadInferenceRegistry()
	if err != nil {
		t.Fatal(err)
	}
	capability, ok := findInferenceCapability(registry, "generate_image")
	if !ok || capability.Provider != "fal-ai" || capability.Model != "black-forest-labs/FLUX.1-schnell" {
		t.Fatalf("generate_image capability = %#v, found=%v", capability, ok)
	}
	if err := validateInferenceRequest(capability, inferenceRequest{Prompt: "A sunset", Width: 1024, Height: 1024}); err != nil {
		t.Fatalf("valid inference request rejected: %v", err)
	}
	for _, request := range []inferenceRequest{
		{Prompt: " ", Width: 1024, Height: 1024},
		{Prompt: "A sunset", Width: 255, Height: 1024},
		{Prompt: "A sunset", Width: 1000, Height: 1024},
	} {
		if err := validateInferenceRequest(capability, request); err == nil {
			t.Errorf("invalid request %#v unexpectedly passed validation", request)
		}
	}
	tooManyPixels := capability
	tooManyPixels.Limits.MaxPixels = 500_000
	if err := validateInferenceRequest(tooManyPixels, inferenceRequest{Prompt: "A sunset", Width: 1024, Height: 1024}); err == nil {
		t.Fatal("request over the pixel limit unexpectedly passed validation")
	}
	bad := capability
	bad.Provider = "unknown-provider"
	if err := validateInferenceCapability(bad); err == nil {
		t.Fatal("unsupported provider unexpectedly passed registry validation")
	}

	editCapability, ok := findInferenceCapability(registry, "image_to_image")
	if !ok || editCapability.Task != "image-to-image" || editCapability.Provider != "fal-ai" || editCapability.Model != "black-forest-labs/flux-3-image-klein" {
		t.Fatalf("image_to_image capability = %#v, found=%v", editCapability, ok)
	}
	if err := validateInferenceRequest(editCapability, inferenceRequest{Prompt: "Turn the cat into a tiger", Image: testPNG(t)}); err != nil {
		t.Fatalf("valid image-to-image request rejected: %v", err)
	}
	for _, request := range []inferenceRequest{
		{Prompt: "Turn the cat into a tiger"},
		{Prompt: " ", Image: testPNG(t)},
		{Prompt: "Edit", Image: bytes.Repeat([]byte("x"), int(editCapability.Limits.MaxInputBytes+1))},
	} {
		if err := validateInferenceRequest(editCapability, request); err == nil {
			t.Errorf("invalid image-to-image request %#v unexpectedly passed validation", request)
		}
	}
}

func TestInferenceToolGeneratesPNGToOutputDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HF_TOKEN", "test-token")
	provider := &stubInferenceProvider{image: testPNG(t)}
	var stdout, stderr bytes.Buffer
	err := (inferenceTool{provider: provider}).RunContext(context.Background(), []string{
		"--prompt", "A sunset", "--width", "512", "--height", "512", "--output", "sunset.png",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("RunContext returned error: %v; stderr=%s", err, stderr.String())
	}
	if provider.request.Prompt != "A sunset" || provider.request.Width != 512 || provider.request.Height != 512 {
		t.Fatalf("provider request = %#v", provider.request)
	}
	outputPath := filepath.Join(home, "evueditout", "sunset.png")
	output, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read generated image: %v", err)
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(output)); err != nil || format != "png" {
		t.Fatalf("output format=%q decode error=%v; want PNG", format, err)
	}
	if err := (inferenceTool{provider: provider}).RunContext(context.Background(), []string{
		"--prompt", "A sunset", "--width", "512", "--height", "512", "--output", "../unsafe.png",
	}, &stdout, &stderr); err == nil {
		t.Fatal("unsafe output path unexpectedly passed validation")
	}
}

func TestInferenceToolEditsImageAndWritesPNG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HF_TOKEN", "test-token")
	inputPath := filepath.Join(t.TempDir(), "cat.png")
	input := testPNG(t)
	if err := os.WriteFile(inputPath, input, 0600); err != nil {
		t.Fatal(err)
	}
	provider := &stubInferenceProvider{image: testPNG(t)}
	var stdout, stderr bytes.Buffer
	err := (inferenceTool{provider: provider}).RunContext(context.Background(), []string{
		"--capability", "image_to_image", "--file", inputPath,
		"--prompt", "Turn the cat into a tiger", "--output", "tiger.png",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("RunContext returned error: %v; stderr=%s", err, stderr.String())
	}
	if provider.request.Prompt != "Turn the cat into a tiger" || !bytes.Equal(provider.request.Image, input) {
		t.Fatalf("provider request = %#v; want prompt and source image", provider.request)
	}
	output, err := os.ReadFile(filepath.Join(home, "evueditout", "tiger.png"))
	if err != nil {
		t.Fatalf("read edited image: %v", err)
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(output)); err != nil || format != "png" {
		t.Fatalf("output format=%q decode error=%v; want PNG", format, err)
	}
}

func TestHuggingFaceProviderRequestAndImageResponse(t *testing.T) {
	imageData := testPNG(t)
	var gotPath string
	var gotRequest map[string]any
	server := newInferenceTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if r.Header.Get("Authorization") != "Bearer hf-test" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&gotRequest); err != nil {
			t.Errorf("decode provider request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"images": []any{map[string]string{
			"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(imageData),
		}}})
	}))
	t.Setenv("HF_TOKEN", "hf-test")
	registry, err := loadInferenceRegistry()
	if err != nil {
		t.Fatal(err)
	}
	capability, _ := findInferenceCapability(registry, "generate_image")
	provider := huggingFaceInferenceProvider{client: server.Client(), routerURL: server.URL}
	result, err := provider.Generate(context.Background(), capability, inferenceRequest{Prompt: "A sunset", Width: 512, Height: 512})
	if err != nil {
		t.Fatalf("Generate returned error: %v", err)
	}
	if gotPath != "/fal-ai/fal-ai/flux/schnell" {
		t.Fatalf("provider path = %q", gotPath)
	}
	if gotRequest["prompt"] != "A sunset" || gotRequest["output_format"] != "png" {
		t.Fatalf("provider request = %#v", gotRequest)
	}
	imageSize, ok := gotRequest["image_size"].(map[string]any)
	if !ok || imageSize["width"] != float64(512) || imageSize["height"] != float64(512) {
		t.Fatalf("image_size = %#v", gotRequest["image_size"])
	}
	if !bytes.Equal(result.Image, imageData) || result.Provider != capability.Provider || result.Model != capability.Model {
		t.Fatalf("provider result metadata/image mismatch: %#v", result)
	}
}

func TestHuggingFaceProviderImageToImageRequestAndResponse(t *testing.T) {
	inputImage := testPNG(t)
	outputImage := testPNG(t)
	var gotPath string
	var gotRequest map[string]any
	server := newInferenceTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if r.Header.Get("Authorization") != "Bearer hf-test" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&gotRequest); err != nil {
			t.Errorf("decode provider request: %v", err)
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(outputImage)
	}))
	t.Setenv("HF_TOKEN", "hf-test")
	registry, err := loadInferenceRegistry()
	if err != nil {
		t.Fatal(err)
	}
	capability, ok := findInferenceCapability(registry, "image_to_image")
	if !ok {
		t.Fatal("image_to_image capability is missing")
	}
	provider := huggingFaceInferenceProvider{client: server.Client(), routerURL: server.URL}
	result, err := provider.Generate(context.Background(), capability, inferenceRequest{Prompt: "Turn the cat into a tiger", Image: inputImage})
	if err != nil {
		t.Fatalf("Generate returned error: %v", err)
	}
	if gotPath != "/fal-ai/blackforestlabs/flux-3/klein/edit-image" {
		t.Fatalf("provider path = %q", gotPath)
	}
	urls, ok := gotRequest["image_urls"].([]any)
	if !ok || len(urls) != 1 || !strings.HasSuffix(fmt.Sprint(urls[0]), ";base64,"+base64.StdEncoding.EncodeToString(inputImage)) {
		t.Fatalf("provider input image does not match source: %#v", gotRequest["image_urls"])
	}
	if gotRequest["prompt"] != "Turn the cat into a tiger" {
		t.Fatalf("provider prompt = %#v", gotRequest["prompt"])
	}
	if !bytes.Equal(result.Image, outputImage) || result.Provider != capability.Provider || result.Model != capability.Model {
		t.Fatalf("provider result metadata/image mismatch: %#v", result)
	}
}

func TestHuggingFaceProviderMappingPreflight(t *testing.T) {
	t.Setenv("HF_TOKEN", "hf-test")
	registry, err := loadInferenceRegistry()
	if err != nil {
		t.Fatal(err)
	}
	capability, _ := findInferenceCapability(registry, "generate_image")
	server := newInferenceTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/models/black-forest-labs/FLUX.1-schnell" || r.URL.Query().Get("expand[]") != "inferenceProviderMapping" {
			t.Errorf("preflight URL = %s", r.URL.String())
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"inferenceProviderMapping": map[string]any{
			"fal-ai": map[string]string{"status": "live", "providerId": "fal-ai/flux/schnell"},
		}})
	}))
	if err := verifyHuggingFaceProviderMappingAt(context.Background(), capability, server.URL, server.Client()); err != nil {
		t.Fatalf("valid provider mapping rejected: %v", err)
	}
	capability.ProviderModelID = "fal-ai/flux/dev"
	if err := verifyHuggingFaceProviderMappingAt(context.Background(), capability, server.URL, server.Client()); err == nil {
		t.Fatal("mismatched provider route unexpectedly passed preflight")
	}
}

func TestInferenceJobSubmitsWithoutFile(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	dataDir := t.TempDir()
	t.Setenv("HOME", dataDir)
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0700); err != nil {
		t.Fatal(err)
	}
	service := newJobService(serverOptions{token: "test-token", dataDir: dataDir, maxBytes: 1 << 20, inferenceDailyLimit: 3})
	provider := &stubInferenceProvider{image: testPNG(t)}
	service.tools["evuinference"] = inferenceTool{provider: provider}
	service.start()
	t.Cleanup(service.cancelAll)
	server := newInferenceTestServer(t, service)
	requestBody := &bytes.Buffer{}
	writer := multipart.NewWriter(requestBody)
	_ = writer.WriteField("module", "evuinference")
	_ = writer.WriteField("options", `{"prompt":"A sunset","width":512,"height":512,"output":"sunset.png"}`)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/jobs", requestBody)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		data, _ := io.ReadAll(response.Body)
		t.Fatalf("status=%d response=%s", response.StatusCode, data)
	}
	var snapshot jobView
	if err := json.NewDecoder(response.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job := service.getJob(snapshot.ID)
		if job != nil && job.snapshot().State == "succeeded" {
			files := job.snapshot().ResultFiles
			if len(files) != 1 || !strings.HasSuffix(files[0], "sunset.png") {
				t.Fatalf("result files = %#v", files)
			}
			if _, err := os.Stat(filepath.Join(service.outputDir, files[0])); err != nil {
				t.Fatalf("generated output missing: %v", err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	job := service.getJob(snapshot.ID)
	if job == nil {
		t.Fatal("submitted inference job not found")
	}
	t.Fatalf("inference job did not succeed: %#v", job.snapshot())
}

func TestInferenceJobImageToImageUploadsSourceAndStoresEditedImage(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	dataDir := t.TempDir()
	t.Setenv("HOME", dataDir)
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0700); err != nil {
		t.Fatal(err)
	}
	service := newJobService(serverOptions{token: "test-token", dataDir: dataDir, maxBytes: 1 << 20, inferenceDailyLimit: 3})
	provider := &stubInferenceProvider{image: testPNG(t)}
	service.tools["evuinference"] = inferenceTool{provider: provider}
	service.start()
	t.Cleanup(service.cancelAll)
	server := newInferenceTestServer(t, service)
	requestBody := &bytes.Buffer{}
	writer := multipart.NewWriter(requestBody)
	if err := writer.WriteField("module", "evuinference"); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("options", `{"capability":"image_to_image","prompt":"Turn the cat into a tiger","output":"tiger.png"}`); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("file", "cat.png")
	if err != nil {
		t.Fatal(err)
	}
	input := testPNG(t)
	if _, err := part.Write(input); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/jobs", requestBody)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		data, _ := io.ReadAll(response.Body)
		t.Fatalf("status=%d response=%s", response.StatusCode, data)
	}
	var snapshot jobView
	if err := json.NewDecoder(response.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job := service.getJob(snapshot.ID)
		if job != nil && job.snapshot().State == "succeeded" {
			if !bytes.Equal(provider.request.Image, input) || provider.request.Prompt != "Turn the cat into a tiger" {
				t.Fatalf("provider request did not receive uploaded image and prompt: %#v", provider.request)
			}
			files := job.snapshot().ResultFiles
			if len(files) != 1 || !strings.HasSuffix(files[0], "tiger.png") {
				t.Fatalf("result files = %#v", files)
			}
			output, err := os.ReadFile(filepath.Join(service.outputDir, files[0]))
			if err != nil {
				t.Fatalf("read edited output: %v", err)
			}
			if _, format, err := image.DecodeConfig(bytes.NewReader(output)); err != nil || format != "png" {
				t.Fatalf("output format=%q decode error=%v; want PNG", format, err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	job := service.getJob(snapshot.ID)
	if job == nil {
		t.Fatal("submitted image-to-image job not found")
	}
	t.Fatalf("image-to-image job did not succeed: %#v", job.snapshot())
}

func TestInferenceUsagePersistsPerClientLimit(t *testing.T) {
	dir := t.TempDir()
	service := newJobService(serverOptions{dataDir: dir, inferenceDailyLimit: 1})
	if err := service.reserveInferenceUsage("client-a"); err != nil {
		t.Fatal(err)
	}
	if err := service.reserveInferenceUsage("client-a"); err == nil || !strings.Contains(err.Error(), "1 jobs per client") {
		t.Fatalf("second request error = %v, want daily limit", err)
	}
	restarted := newJobService(serverOptions{dataDir: dir, inferenceDailyLimit: 1})
	if err := restarted.reserveInferenceUsage("client-a"); err == nil {
		t.Fatal("usage limit did not persist through server recreation")
	}
	if err := restarted.reserveInferenceUsage("client-b"); err != nil {
		t.Fatalf("separate client was incorrectly limited: %v", err)
	}
}
