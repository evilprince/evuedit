package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var fakeMP4 = []byte("\x00\x00\x00\x18ftypisom-fake-video")

func videoCapability(t *testing.T) inferenceCapability {
	t.Helper()
	registry, err := loadInferenceRegistry()
	if err != nil {
		t.Fatal(err)
	}
	capability, ok := findInferenceCapability(registry, "image_to_video")
	if !ok {
		t.Fatal("image_to_video is missing")
	}
	return capability
}

// enableVideo points the registry at a copy with image_to_video switched on.
func enableVideo(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile(defaultInferenceRegistry)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(data), `"enabled": false`, `"enabled": true`, 1)
	path := filepath.Join(t.TempDir(), "registry.json")
	if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EVUEDIT_INFERENCE_REGISTRY", path)
}

func TestImageToVideoIsDisabledByDefault(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	capability := videoCapability(t)
	if capability.Enabled {
		t.Fatal("image_to_video must stay opt-in because of its license")
	}
	err := (inferenceTool{}).Run([]string{"--capability", "image_to_video", "--file", "x.png", "--prompt", "move"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("err = %v", err)
	}
}

type videoServer struct {
	statuses  []string
	payload   map[string]any
	submits   int
	video     []byte
	submitURL string
}

func (v *videoServer) start(t *testing.T) (*httptest.Server, huggingFaceInferenceProvider) {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch {
		case r.URL.Path == "/file.mp4":
			if auth != "" {
				t.Error("token sent to the download address")
			}
			_, _ = w.Write(v.video)
		case r.Method == http.MethodPost:
			v.submits++
			v.submitURL = r.URL.String()
			_ = json.NewDecoder(r.Body).Decode(&v.payload)
			_, _ = w.Write([]byte(`{"request_id":"job-1","status":"IN_QUEUE","response_url":"https://queue.fal.run/minimax/h3/requests/job-1"}`))
		case strings.HasSuffix(r.URL.Path, "/status"):
			status := v.statuses[0]
			if len(v.statuses) > 1 {
				v.statuses = v.statuses[1:]
			}
			_, _ = w.Write([]byte(`{"status":"` + status + `"}`))
		default:
			if r.URL.Path != "/fal-ai/minimax/h3/requests/job-1" || r.URL.RawQuery != "_subdomain=queue" || auth != "Bearer test-token" {
				t.Errorf("result request %s auth=%q", r.URL, auth)
			}
			_, _ = w.Write([]byte(`{"video":{"url":"` + server.URL + `/file.mp4"}}`))
		}
	}))
	t.Cleanup(server.Close)
	provider := huggingFaceInferenceProvider{client: server.Client(), routerURL: server.URL, pollInterval: time.Millisecond,
		allowVideoURL: func(u *url.URL) bool { return strings.HasPrefix(u.String(), server.URL) }}
	return server, provider
}

func TestImageToVideoQueueFlow(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	v := &videoServer{statuses: []string{"IN_QUEUE", "IN_PROGRESS", "COMPLETED"}, video: fakeMP4}
	_, provider := v.start(t)
	result, err := provider.Generate(context.Background(), videoCapability(t), inferenceRequest{Prompt: "The cat starts to dance", Image: testPNG(t)})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(result.Image, fakeMP4) || result.ContentType != "video/mp4" || result.RequestID != "job-1" || v.submits != 1 {
		t.Fatalf("result = %+v submits=%d", result, v.submits)
	}
	if v.submitURL != "/fal-ai/minimax/h3/image-to-video/lora?_subdomain=queue" {
		t.Fatalf("submit url = %s", v.submitURL)
	}
	if v.payload["prompt"] != "r34l1sm, The cat starts to dance" || v.payload["duration"] != float64(5) || v.payload["resolution"] != "768P" {
		t.Fatalf("payload = %v", v.payload)
	}
	if image, _ := v.payload["image_url"].(string); !strings.HasPrefix(image, "data:image/png;base64,") {
		t.Fatalf("image_url = %.40s", image)
	}
	lora := v.payload["loras"].([]any)[0].(map[string]any)
	if lora["path"] != "https://huggingface.co/fal/MiniMax-H3-Realism-People-LoRA/resolve/main/h3-realism-people-t2v-i2v-r2v.safetensors" || lora["scale"] != float64(1) {
		t.Fatalf("lora = %v", lora)
	}
}

func TestImageToVideoFailures(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	capability := videoCapability(t)
	request := inferenceRequest{Prompt: "move", Image: testPNG(t)}

	v := &videoServer{statuses: []string{"FAILED"}, video: fakeMP4}
	_, provider := v.start(t)
	if _, err := provider.Generate(context.Background(), capability, request); err == nil || !strings.Contains(err.Error(), "FAILED") {
		t.Fatalf("failed status: %v", err)
	}

	v = &videoServer{statuses: []string{"IN_PROGRESS"}, video: fakeMP4}
	_, provider = v.start(t)
	short := capability
	short.Limits.TimeoutSeconds = 1
	provider.pollInterval = 50 * time.Millisecond
	if _, err := provider.Generate(context.Background(), short, request); err == nil || !strings.Contains(err.Error(), "job-1") || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("timeout: %v", err)
	}

	v = &videoServer{statuses: []string{"COMPLETED"}, video: []byte("<html>not a video</html>")}
	_, provider = v.start(t)
	if _, err := provider.Generate(context.Background(), capability, request); err == nil || !strings.Contains(err.Error(), "MP4") {
		t.Fatalf("not mp4: %v", err)
	}

	v = &videoServer{statuses: []string{"COMPLETED"}, video: fakeMP4}
	_, provider = v.start(t)
	small := capability
	small.Limits.MaxOutputBytes = 4
	if _, err := provider.Generate(context.Background(), small, request); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("size: %v", err)
	}

	v = &videoServer{statuses: []string{"COMPLETED"}, video: fakeMP4}
	_, provider = v.start(t)
	provider.allowVideoURL = nil // production rule rejects a local http URL
	if _, err := provider.Generate(context.Background(), capability, request); err == nil || !strings.Contains(err.Error(), "untrusted") {
		t.Fatalf("host rule: %v", err)
	}
}

func TestAllowedVideoURL(t *testing.T) {
	for address, want := range map[string]bool{
		"https://v3b.fal.media/a.mp4": true, "https://fal.media/a.mp4": true, "https://storage.googleapis.com/x": true,
		"http://fal.media/a.mp4": false, "https://fal.media.evil.example/a": false, "https://evilfal.media/a": false,
		"https://u:p@fal.media/a": false, "file:///etc/passwd": false,
	} {
		parsed, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if allowedVideoURL(parsed) != want {
			t.Errorf("%s allowed=%v, want %v", address, !want, want)
		}
	}
}

func TestImageToVideoCLIAndPlanner(t *testing.T) {
	enableVideo(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HF_TOKEN", "test-token")
	input := filepath.Join(t.TempDir(), "cat.png")
	if err := os.WriteFile(input, testPNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	provider := &stubInferenceProvider{image: fakeMP4}
	var out bytes.Buffer
	args := []string{"--capability", "image_to_video", "--file", input, "--prompt", "dance", "--duration", "6"}
	if err := (inferenceTool{provider: provider}).Run(args, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(home, "evueditout", "generated-video.mp4"))
	if err != nil || !bytes.Equal(saved, fakeMP4) || provider.request.Duration != 6 || !strings.Contains(out.String(), "Generated video:") {
		t.Fatalf("err=%v duration=%d out=%s", err, provider.request.Duration, out.String())
	}
	for name, bad := range map[string][]string{
		"png output":   {"--capability", "image_to_video", "--file", input, "--prompt", "x", "--output", "a.png"},
		"duration":     {"--capability", "image_to_video", "--file", input, "--prompt", "x", "--duration", "60", "--output", "b.mp4"},
		"no file":      {"--capability", "image_to_video", "--prompt", "x"},
		"wrong module": {"--prompt", "x", "--duration", "5"},
	} {
		if err := (inferenceTool{provider: provider}).Run(bad, io.Discard, io.Discard); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	definition, err := inferenceJobDefinition(map[string]json.RawMessage{"capability": json.RawMessage(`"image_to_video"`)})
	if err != nil || definition.Name != "image_to_video" {
		t.Fatalf("job definition: %v", err)
	}
	if err := validateWorkflowArguments(definition, nil, 1); err == nil || !strings.Contains(err.Error(), "not supported in workflows") {
		t.Fatal("video accepted in a workflow")
	}
	var suggestion strings.Builder
	if err := printSuggestion(&suggestion, plannerOutput{Name: "image_to_video", Arguments: `{"capability":"image_to_video","file":"cat.png","prompt":"dance","duration":null,"output":"v.mp4"}`}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(suggestion.String(), "--module evuinference") || strings.Contains(suggestion.String(), "--duration") {
		t.Fatalf("suggestion:\n%s", suggestion.String())
	}
}

func TestCapabilityOptInVariable(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	t.Setenv(optInVariable, "")
	err := (inferenceTool{}).Run([]string{"--capability", "image_to_video", "--file", "x.png", "--prompt", "move"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), optInVariable+"=image_to_video") || !strings.Contains(err.Error(), "US, EU") {
		t.Fatalf("disabled error = %v", err)
	}
	if enabled, err := inferenceCapabilityEnabled("image_to_video"); err != nil || enabled {
		t.Fatalf("enabled=%v err=%v", enabled, err)
	}
	t.Setenv(optInVariable, " image_to_video ,")
	if enabled, err := inferenceCapabilityEnabled("image_to_video"); err != nil || !enabled {
		t.Fatalf("after opt-in enabled=%v err=%v", enabled, err)
	}
	t.Setenv(optInVariable, "image_to_vidoe")
	if _, err := loadInferenceRegistry(); err == nil || !strings.Contains(err.Error(), "unknown inference capability") {
		t.Fatalf("typo accepted: %v", err)
	}
}

// The evuai path: a planner reply with a local image path becomes a command that runs.
func TestEvuaiRunsImageToVideo(t *testing.T) {
	t.Setenv(optInVariable, "image_to_video")
	t.Setenv("HF_TOKEN", "test-token")
	t.Setenv("HOME", t.TempDir())
	tools, err := loadPlannerTools("evuinference")
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, tool := range tools {
		listed = listed || tool.Name == "image_to_video"
	}
	if !listed {
		t.Fatal("planner does not offer image_to_video after opt-in")
	}
	call := plannerOutput{Name: "image_to_video", Arguments: `{"capability":"image_to_video","file":"./cat.png","prompt":"start dancing","duration":6,"output":"dance.mp4"}`}
	module, args, command, _, err := plannerCommand(call)
	if err != nil || module != "evuinference" {
		t.Fatalf("module=%q err=%v", module, err)
	}
	for _, want := range []string{"--capability 'image_to_video'", "--file './cat.png'", "--duration '6'", "--output 'dance.mp4'"} {
		if !strings.Contains(command, want) {
			t.Fatalf("command missing %q: %s", want, command)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cat.png"), testPNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	provider := &stubInferenceProvider{image: fakeMP4}
	var out bytes.Buffer
	// args start with "--module evuinference"; the module receives the rest.
	if err := (inferenceTool{provider: provider}).Run(args[2:], &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if provider.request.Duration != 6 || !strings.Contains(out.String(), "Generated video:") {
		t.Fatalf("duration=%d out=%s", provider.request.Duration, out.String())
	}
}
