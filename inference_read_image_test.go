package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Server jobs look the tool up by capability name, so every text capability needs one.
func TestEveryCapabilityHasATool(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	for _, name := range []string{"generate_text", "analyze_text", "read_image"} {
		options := map[string]json.RawMessage{"capability": json.RawMessage(`"` + name + `"`)}
		if _, err := inferenceJobDefinition(options); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestReadImageSendsThePhoto(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	registry, err := loadInferenceRegistry()
	if err != nil {
		t.Fatal(err)
	}
	capability, ok := findInferenceCapability(registry, "read_image")
	if !ok || !capability.Enabled {
		t.Fatal("read_image is not available")
	}
	var sent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = string(body)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"damage\":\"dent\"}"}}]}`)
	}))
	defer server.Close()
	provider := huggingFaceInferenceProvider{client: server.Client(), routerURL: server.URL}
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0}
	result, err := provider.Generate(context.Background(), capability, inferenceRequest{Prompt: "what is damaged?", Width: 100, Image: jpeg})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != `{"damage":"dent"}` || !strings.Contains(sent, `"image_url"`) || !strings.Contains(sent, "data:image/jpeg;base64,") {
		t.Fatalf("text=%q request=%s", result.Text, sent)
	}
}

// The planner may ask for answer.json; the job must still write a .txt file.
func TestTextJobOutputIsAlwaysTxt(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	for _, name := range []string{"generate_text", "analyze_text"} {
		options := map[string]json.RawMessage{}
		for key, value := range map[string]string{"capability": `"` + name + `"`, "prompt": `"x"`, "max_tokens": `10`, "output": `"invoice.json"`} {
			options[key] = json.RawMessage(value)
		}
		definition, err := inferenceJobDefinition(options)
		if err != nil {
			t.Fatal(err)
		}
		args, err := buildJobArgs("evuinference", options, map[string]string{}, definition, t.TempDir(), "job")
		if err != nil {
			t.Fatal(err)
		}
		if joined := strings.Join(args, " "); !strings.Contains(joined, ".txt") || strings.Contains(joined, ".json") {
			t.Fatalf("%s args: %s", name, joined)
		}
	}
}

// The planner sends a null file for an uploaded photo; the job must use the upload.
func TestReadImageTakesTheUploadedPhoto(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	arguments := json.RawMessage(`{"capability":"read_image","file":null,"prompt":"x","max_tokens":10,"output":"damage.json"}`)
	var options map[string]json.RawMessage
	if err := json.Unmarshal(arguments, &options); err != nil {
		t.Fatal(err)
	}
	definition, err := inferenceJobDefinition(options)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateInferenceToolArguments(arguments, definition.Parameters); err != nil {
		t.Fatal(err)
	}
	args, err := buildJobArgs("evuinference", options, map[string]string{"file": "/uploads/photo.jpg"}, definition, t.TempDir(), "job")
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(args, " "); !strings.Contains(joined, "--file /uploads/photo.jpg") {
		t.Fatalf("args: %s", joined)
	}
}

// An uploaded image has no path, so the planner may send a null file for an edit too.
func TestImageEditAcceptsNullFile(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	arguments := json.RawMessage(`{"capability":"image_to_image","file":null,"prompt":"x","output":"edit.png"}`)
	definition, err := inferenceJobDefinition(map[string]json.RawMessage{"capability": json.RawMessage(`"image_to_image"`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := validateInferenceToolArguments(arguments, definition.Parameters); err != nil {
		t.Fatal(err)
	}
}

// An edit keeps the size of the photo, which is often larger than a generated image.
func TestEditOutputMayBeAsLargeAsTheCapabilityAllows(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 2621, 1960))); err != nil {
		t.Fatal(err)
	}
	if _, err := normalizePNG(data.Bytes(), 4096); err != nil {
		t.Fatal(err)
	}
	if _, err := normalizePNG(data.Bytes(), 0); err == nil {
		t.Fatal("expected the default limit to reject a 2621 pixel wide image")
	}
}

// A planner's guess of 100 tokens cut a damage list off.
func TestPlannedTextAnswersGetEnoughTokens(t *testing.T) {
	for _, name := range []string{"generate_text", "analyze_text", "read_image"} {
		if got := string(raiseTextTokens(name, json.RawMessage(`{"max_tokens":100}`))); got != `{"max_tokens":2048}` {
			t.Fatalf("%s: %s", name, got)
		}
		if got := string(raiseTextTokens(name, json.RawMessage(`{"max_tokens":8000}`))); got != `{"max_tokens":8000}` {
			t.Fatalf("%s lowered or changed: %s", name, got)
		}
	}
}

// The Evu AI page always asks the inference agent, so background removal must be reachable from it.
func TestInferenceAgentCanRemoveBackgrounds(t *testing.T) {
	modules, err := modulesForPlannerAgent("inference", plannerModules)
	if err != nil {
		t.Fatal(err)
	}
	if names := plannerModuleNames(modules); !strings.Contains(names, "evubgrm") || !strings.Contains(names, "evuinference") {
		t.Fatalf("modules = %s", names)
	}
}
