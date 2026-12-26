package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type fakeMarketingTool struct{ marketingTool }

func (fakeMarketingTool) RunContext(_ context.Context, _ []string, stdout, _ io.Writer) error {
	_, err := fmt.Fprintln(stdout, `{"results":[{"campaign":{"name":"Test"}}]}`)
	return err
}

func TestGoogleAdsQueryJobReturnsReport(t *testing.T) {
	service := newJobService(serverOptions{token: "test-token", dataDir: t.TempDir(), maxBytes: 1 << 20})
	defer service.cancelAll()
	service.tools["evumarketing"] = fakeMarketingTool{}
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "options.json"), []byte(`{"args":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	job := newServerJob(context.Background(), "job1", "evumarketing", workspace)
	service.runJob(job)
	view := job.snapshot()
	if view.State != "succeeded" {
		t.Fatalf("state=%s error=%s", view.State, view.Error)
	}
	if len(view.ResultFiles) != 1 || view.ResultFiles[0] != "google-ads-job1.json" {
		t.Fatalf("result files = %v", view.ResultFiles)
	}
}
