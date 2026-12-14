package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func submitDamageJob(t *testing.T, serverURL, options string, withFile bool) *http.Response {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("module", "evudamage")
	_ = writer.WriteField("options", options)
	if withFile {
		part, err := writer.CreateFormFile("file", "car.jpg")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte("not a real photo; the fake runner never reads it"))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, serverURL+"/v1/jobs", body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func TestDamageServerJobReturnsReportAndAnnotatedImage(t *testing.T) {
	damageEnv(t)
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0700); err != nil {
		t.Fatal(err)
	}
	service := newJobService(serverOptions{token: "test-token", dataDir: dataDir, maxBytes: 1 << 20})
	service.start()
	t.Cleanup(service.cancelAll)
	server := newInferenceTestServer(t, service)

	response := submitDamageJob(t, server.URL, `{"file":null,"input_dir":null,"output":null,"conf":null,"output_dir":null}`, true)
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		data, _ := io.ReadAll(response.Body)
		t.Fatalf("status=%d response=%s", response.StatusCode, data)
	}
	var snapshot jobView
	if err := json.NewDecoder(response.Body).Decode(&snapshot); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job := service.getJob(snapshot.ID)
		view := job.snapshot()
		if view.State == "failed" {
			t.Fatalf("job failed: %s", view.Error)
		}
		if view.State != "succeeded" {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		var report, image string
		for _, name := range view.ResultFiles {
			switch {
			case strings.HasSuffix(name, "-annotated.jpg"):
				image = name
			case strings.HasSuffix(name, ".json"):
				report = name
			}
		}
		if report == "" || image == "" || len(view.ResultFiles) != 2 {
			t.Fatalf("result files = %#v, want one report and one annotated image", view.ResultFiles)
		}
		if !strings.HasPrefix(report, snapshot.ID+"-") || report != strings.TrimSuffix(image, "-annotated.jpg")+".json" {
			t.Fatalf("outputs are not job-scoped base names: %#v", view.ResultFiles)
		}
		for _, name := range view.ResultFiles {
			if _, err := os.Stat(filepath.Join(service.outputDir, name)); err != nil {
				t.Fatalf("output %s missing from the server output directory: %v", name, err)
			}
		}
		out, err := buildJobResponse(job, service.outputDir)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Answer, "Detected 3 damage region(s)") || !strings.Contains(out.Answer, "human review") {
			t.Fatalf("answer = %q", out.Answer)
		}
		raw, ok := out.RawData.(map[string]any)
		if !ok || raw["requiresHumanReview"] != true {
			t.Fatalf("rawData = %#v", out.RawData)
		}
		return
	}
	t.Fatal("job did not finish")
}

func TestDamageServerJobRejectsFoldersAndMissingFile(t *testing.T) {
	damageEnv(t)
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0700); err != nil {
		t.Fatal(err)
	}
	service := newJobService(serverOptions{token: "test-token", dataDir: dataDir, maxBytes: 1 << 20})
	service.start()
	t.Cleanup(service.cancelAll)
	server := newInferenceTestServer(t, service)

	folder := submitDamageJob(t, server.URL, `{"file":null,"input_dir":"/tmp","output":null,"conf":null,"output_dir":null}`, true)
	defer folder.Body.Close()
	if folder.StatusCode != http.StatusBadRequest {
		t.Fatalf("folder job status = %d, want 400", folder.StatusCode)
	}
	missing := submitDamageJob(t, server.URL, `{"file":null,"input_dir":null,"output":null,"conf":null,"output_dir":null}`, false)
	defer missing.Body.Close()
	if missing.StatusCode != http.StatusBadRequest {
		t.Fatalf("job without a photo status = %d, want 400", missing.StatusCode)
	}
}

func TestDamageCapabilityAdvertisedOnlyWithRuntime(t *testing.T) {
	list := func() string {
		service := newJobService(serverOptions{token: "test-token", dataDir: t.TempDir(), maxBytes: 1 << 20})
		server := newInferenceTestServer(t, service)
		request, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/capabilities", nil)
		request.Header.Set("Authorization", "Bearer test-token")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		return string(data)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVU_DAMAGE_PYTHON", "")
	t.Setenv("EVU_DAMAGE_VENV", "")
	t.Setenv("EVU_DAMAGE_WEIGHTS", "")
	if strings.Contains(list(), `"evudamage"`) {
		t.Fatal("evudamage advertised even though the runtime is not installed")
	}
	damageEnv(t)
	if !strings.Contains(list(), `"evudamage"`) {
		t.Fatal("evudamage not advertised even though the runtime is installed")
	}
}

func TestPinDamageRuntimeSurvivesHomeChange(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(home, ".local", "share", "evuedit")
	for path, size := range map[string]int{
		filepath.Join(base, "damage-venv", "bin", "python"): 10,
		filepath.Join(base, "damage-models", "trained.pt"):  8192,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), size), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("EVU_DAMAGE_PYTHON", "")
	t.Setenv("EVU_DAMAGE_VENV", "")
	t.Setenv("EVU_DAMAGE_WEIGHTS", "")
	pinDamageRuntime(home)
	t.Setenv("HOME", t.TempDir()) // what the server does to its data directory
	if !damageRuntimeAvailable() {
		t.Fatal("damage runtime not found after HOME changed")
	}

	t.Setenv("EVU_DAMAGE_PYTHON", "/explicit/python")
	pinDamageRuntime(home)
	if got := os.Getenv("EVU_DAMAGE_PYTHON"); got != "/explicit/python" {
		t.Fatalf("explicit EVU_DAMAGE_PYTHON was overridden: %q", got)
	}
}
