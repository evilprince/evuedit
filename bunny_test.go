package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBunnyConfigFromEnvironment(t *testing.T) {
	t.Run("disabled when unset", func(t *testing.T) {
		for _, key := range []string{"EVUEDIT_BUNNY_STORAGE_ZONE", "EVUEDIT_BUNNY_STORAGE_PASSWORD", "EVUEDIT_BUNNY_STORAGE_ENDPOINT", "EVUEDIT_BUNNY_CDN_BASE_URL", "EVUEDIT_BUNNY_STORAGE_PATH"} {
			t.Setenv(key, "")
		}
		config, err := bunnyConfigFromEnv()
		if err != nil || config != nil {
			t.Fatalf("config = %#v, err = %v; want disabled", config, err)
		}
	})
	t.Run("loads complete configuration", func(t *testing.T) {
		t.Setenv("EVUEDIT_BUNNY_STORAGE_ZONE", "media-zone")
		t.Setenv("EVUEDIT_BUNNY_STORAGE_PASSWORD", "secret-value")
		t.Setenv("EVUEDIT_BUNNY_STORAGE_ENDPOINT", "https://sg.storage.bunnycdn.com")
		t.Setenv("EVUEDIT_BUNNY_CDN_BASE_URL", "https://assets.b-cdn.net")
		t.Setenv("EVUEDIT_BUNNY_STORAGE_PATH", "generated/images")
		config, err := bunnyConfigFromEnv()
		if err != nil {
			t.Fatal(err)
		}
		if config == nil || config.storageZone != "media-zone" || config.storagePath != "generated/images" {
			t.Fatalf("unexpected Bunny config: %#v", config)
		}
	})
	t.Run("rejects partial configuration", func(t *testing.T) {
		for _, key := range []string{"EVUEDIT_BUNNY_STORAGE_ZONE", "EVUEDIT_BUNNY_STORAGE_PASSWORD", "EVUEDIT_BUNNY_STORAGE_ENDPOINT", "EVUEDIT_BUNNY_CDN_BASE_URL", "EVUEDIT_BUNNY_STORAGE_PATH"} {
			t.Setenv(key, "")
		}
		t.Setenv("EVUEDIT_BUNNY_STORAGE_ZONE", "media-zone")
		if _, err := bunnyConfigFromEnv(); err == nil || !strings.Contains(err.Error(), "requires") {
			t.Fatalf("partial configuration error = %v", err)
		}
	})
	t.Run("requires HTTPS endpoints", func(t *testing.T) {
		if _, err := parseBunnyBaseURL("http://storage.example", "endpoint"); err == nil {
			t.Fatal("accepted non-HTTPS Bunny endpoint")
		}
	})
}

func TestBunnyObjectAndPublicURLPaths(t *testing.T) {
	endpoint, _ := url.Parse("https://sg.storage.bunnycdn.com")
	cdn, _ := url.Parse("https://assets.b-cdn.net")
	if got, want := bunnyObjectURL(endpoint, "media-zone", "evuedit/job-123/my file.jpg"), "https://sg.storage.bunnycdn.com/media-zone/evuedit/job-123/my%20file.jpg"; got != want {
		t.Fatalf("storage URL = %q, want %q", got, want)
	}
	if got, want := bunnyPublicURL(cdn, "evuedit/job-123/my file.jpg"), "https://assets.b-cdn.net/evuedit/job-123/my%20file.jpg"; got != want {
		t.Fatalf("CDN URL = %q, want %q", got, want)
	}
}

func TestUploadJobImagesSendsBinaryAndReturnsCDNURL(t *testing.T) {
	var gotMethod, gotPath, gotAccessKey, gotContentType, gotBody string
	received := make(chan struct{}, 1)
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.EscapedPath()
		gotAccessKey, gotContentType = r.Header.Get("AccessKey"), r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		received <- struct{}{}
		w.WriteHeader(http.StatusCreated)
	}))
	defer storage.Close()
	outputDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outputDir, "thumb.jpg"), []byte("jpeg-binary"), 0600); err != nil {
		t.Fatal(err)
	}
	endpoint, _ := url.Parse(storage.URL)
	cdn, _ := url.Parse("https://assets.b-cdn.net")
	config := &bunnyConfig{storageZone: "media-zone", password: "zone-password", endpoint: endpoint, cdnBase: cdn, storagePath: "evuedit"}
	urls, err := uploadJobImagesWithClient(context.Background(), storage.Client(), config, outputDir, "job-77", []string{"thumb.jpg", "movie.mp4"})
	if err != nil {
		t.Fatal(err)
	}
	<-received
	if gotMethod != http.MethodPut || gotPath != "/media-zone/evuedit/job-77/thumb.jpg" || gotAccessKey != "zone-password" || gotContentType != "image/jpeg" || gotBody != "jpeg-binary" {
		t.Fatalf("upload request method=%q path=%q accessKey=%q contentType=%q body=%q", gotMethod, gotPath, gotAccessKey, gotContentType, gotBody)
	}
	want := map[string]string{"thumb.jpg": "https://assets.b-cdn.net/evuedit/job-77/thumb.jpg"}
	if !reflect.DeepEqual(urls, want) {
		t.Fatalf("uploaded URLs = %#v, want %#v", urls, want)
	}
}

func TestStructuredContentAcceptsAssetsAndRejectsUnsafePlacement(t *testing.T) {
	valid := `{"headline":{"text":"A FAIR PRICE"},"assets":[{"type":"logo","src":"https://cdn.example.org/brand.svg","position":{"x":0.05,"y":0.03},"size":{"width":0.25,"height":0.1},"fit":"contain"}]}`
	contentPath := filepath.Join(t.TempDir(), "content.json")
	if err := os.WriteFile(contentPath, []byte(valid), 0600); err != nil {
		t.Fatal(err)
	}
	content, err := readThumbContent(contentPath)
	if err != nil {
		t.Fatalf("valid structured content rejected: %v", err)
	}
	if len(content.Assets) != 1 || content.Assets[0].Type != "logo" {
		t.Fatalf("assets = %#v", content.Assets)
	}
	invalid := strings.Replace(valid, `"x":0.05`, `"x":0.9`, 1)
	if err := os.WriteFile(contentPath, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readThumbContent(contentPath); err == nil || !strings.Contains(err.Error(), "normalized fractions") {
		t.Fatalf("invalid placement error = %v", err)
	}
}

func TestThumbAssetURLValidation(t *testing.T) {
	for _, raw := range []string{"http://cdn.example.org/logo.svg", "https://user:password@cdn.example.org/logo.svg", "https://127.0.0.1/logo.svg"} {
		if err := validateThumbAssetURL(raw); err == nil {
			t.Errorf("accepted unsafe asset URL %q", raw)
		}
	}
	if err := validateThumbAssetURL("https://cdn.example.org/logo.svg"); err != nil {
		t.Fatalf("rejected public HTTPS URL: %v", err)
	}
	if !unsafeThumbSVG.Match([]byte(`<svg><script>alert(1)</script></svg>`)) || !unsafeThumbSVG.Match([]byte(`<svg><image href = "https://example.org/a.png"/></svg>`)) {
		t.Fatal("SVG active/external content filter did not catch unsafe markup")
	}
}

func TestServerJobSnapshotIncludesCDNResultURLs(t *testing.T) {
	job := newServerJob(context.Background(), "job-result-url", "evuthumb", t.TempDir())
	want := map[string]string{"thumb.jpg": "https://assets.b-cdn.net/evuedit/job-result-url/thumb.jpg"}
	job.setResultURLs(want)
	snapshot := job.snapshot()
	if !reflect.DeepEqual(snapshot.ResultURLs, want) {
		t.Fatalf("result URLs = %#v, want %#v", snapshot.ResultURLs, want)
	}
}

func TestEvuthumbPlannerSchemaIncludesStructuredContentAndCDNDescription(t *testing.T) {
	definitions, err := loadPlannerTools("evuthumb")
	if err != nil {
		t.Fatal(err)
	}
	if len(definitions) != 1 {
		t.Fatalf("loaded %d evuthumb definitions, want 1", len(definitions))
	}
	definition := definitions[0]
	var schema struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(definition.Parameters, &schema); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"content_file", "platform", "template"} {
		if _, ok := schema.Properties[field]; !ok {
			t.Errorf("tool schema is missing %q", field)
		}
	}
	if !containsTest(schema.Properties["platform"].Enum, "instagram-feed") || !containsTest(schema.Properties["template"].Enum, "automotive-offer") {
		t.Fatal("tool schema is missing the 4:5 platform or structured template")
	}
	if !strings.Contains(definition.Description, "Bunny") {
		t.Fatal("tool description does not explain optional Bunny CDN publishing")
	}
	if !allowedUploadField("evuthumb", "content_file", map[string]plannerTool{"evuthumb": definition}) {
		t.Fatal("server does not allow content_file multipart uploads")
	}
}

func containsTest(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
