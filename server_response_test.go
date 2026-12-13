package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJobResponseReturnsReadableRawJSONOnceAndIncludesFileURL(t *testing.T) {
	service, job := newResponseTestJob(t, "response-once")
	content := `{"answer":"Extraction completed","data":{"case_number":"CASE-42","amount":1200},"evidence":[{"page":2}]}`
	if err := os.WriteFile(filepath.Join(service.outputDir, "answer.txt"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	job.setResults([]string{"answer.txt"})
	response, err := buildJobResponse(job, service.outputDir)
	if err != nil {
		t.Fatalf("build job response: %v", err)
	}
	if response.Answer != "Extraction completed" {
		t.Fatalf("answer = %q", response.Answer)
	}
	raw, ok := response.RawData.(map[string]any)
	if !ok || raw["answer"] != "Extraction completed" {
		t.Fatalf("rawData = %#v, want parsed JSON object", response.RawData)
	}
	if len(response.Files) != 1 || response.Files[0].MediaType != "text/plain; charset=utf-8" {
		t.Fatalf("files = %#v", response.Files)
	}
	job.setResponse(response, time.Now().Add(time.Minute))
	job.setState("succeeded", "Job completed")

	request := httptest.NewRequest(http.MethodGet, "/v1/jobs/response-once/response", nil)
	request.Host = "evuedit.example"
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("Authorization", "Bearer test-token")
	recorder := httptest.NewRecorder()
	service.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("response status = %d, body: %s", recorder.Code, recorder.Body.String())
	}
	var got jobResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode JSON response: %v", err)
	}
	if got.Answer != "Extraction completed" || got.JobID != job.id {
		t.Fatalf("JSON response = %#v", got)
	}
	if got.Files[0].URL != "https://evuedit.example/v1/jobs/response-once/files/answer.txt" {
		t.Fatalf("file URL = %q", got.Files[0].URL)
	}

	second := httptest.NewRecorder()
	service.ServeHTTP(second, authenticatedRequest(http.MethodGet, "/v1/jobs/response-once/result"))
	if second.Code != http.StatusGone || !strings.Contains(second.Body.String(), "response_expired") {
		t.Fatalf("second response status/body = %d %s", second.Code, second.Body.String())
	}

	fileRecorder := httptest.NewRecorder()
	service.ServeHTTP(fileRecorder, authenticatedRequest(http.MethodGet, "/v1/jobs/response-once/files/answer.txt"))
	if fileRecorder.Code != http.StatusOK || fileRecorder.Body.String() != content {
		t.Fatalf("local file response status/body = %d %q", fileRecorder.Code, fileRecorder.Body.String())
	}
}

func TestJobResponseUsesBunnyURLAndFileRouteServesHostOutput(t *testing.T) {
	service, job := newResponseTestJob(t, "response-file")
	imageData := []byte("image bytes")
	if err := os.WriteFile(filepath.Join(service.outputDir, "preview.jpg"), imageData, 0600); err != nil {
		t.Fatal(err)
	}
	job.setResults([]string{"preview.jpg"})
	job.setResultURLs(map[string]string{"preview.jpg": "https://cdn.example/preview.jpg"})
	response, err := buildJobResponse(job, service.outputDir)
	if err != nil {
		t.Fatalf("build job response: %v", err)
	}
	if response.Files[0].URL != "https://cdn.example/preview.jpg" {
		t.Fatalf("Bunny URL = %q", response.Files[0].URL)
	}
	job.setResponse(response, time.Now().Add(time.Minute))
	job.setState("succeeded", "Job completed")

	request := authenticatedRequest(http.MethodGet, "/v1/jobs/response-file/files/preview.jpg")
	recorder := httptest.NewRecorder()
	service.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusFound || recorder.Header().Get("Location") != "https://cdn.example/preview.jpg" {
		t.Fatalf("Bunny file route status/location = %d %q", recorder.Code, recorder.Header().Get("Location"))
	}
}

func TestJobResponseExpiresAfterOneMinute(t *testing.T) {
	job := &serverJob{id: "expired"}
	job.setResponse(jobResponse{JobID: job.id, Answer: "too late"}, time.Now().Add(-time.Second))
	if response, ok := job.takeResponse(time.Now()); ok || response != nil {
		t.Fatalf("expired response returned: %#v", response)
	}
}

func newResponseTestJob(t *testing.T, id string) (*jobService, *serverJob) {
	t.Helper()
	service := newJobService(serverOptions{token: "test-token", dataDir: t.TempDir()})
	if err := os.MkdirAll(service.outputDir, 0700); err != nil {
		t.Fatal(err)
	}
	job := newServerJob(service.rootCtx, id, "evuinference", t.TempDir())
	job.ownerTokenID = "admin"
	service.jobs[id] = job
	t.Cleanup(service.cancelAll)
	return service, job
}

func authenticatedRequest(method, path string) *http.Request {
	request := httptest.NewRequest(method, path, nil)
	request.Header.Set("Authorization", "Bearer test-token")
	return request
}
