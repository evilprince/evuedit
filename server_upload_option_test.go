package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUploadReplacesPlannerFileName(t *testing.T) {
	tools, err := loadPlannerTools("evumarketing")
	if err != nil {
		t.Fatal(err)
	}
	var upload plannerTool
	for _, tool := range tools {
		if tool.Name == "upload_assets_to_google_ads" {
			upload = tool
		}
	}
	options := func() map[string]json.RawMessage {
		return map[string]json.RawMessage{"file": json.RawMessage(`"user_photo.png"`)}
	}
	args, err := buildJobArgs("evumarketing", options(), map[string]string{"file": "/uploads/real.png"}, upload, t.TempDir(), "job1")
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(args, " "); !strings.Contains(joined, "/uploads/real.png") || strings.Contains(joined, "user_photo.png") {
		t.Fatalf("args = %v", args)
	}
	// Without an upload, a path from the caller is still refused.
	if _, err := buildJobArgs("evumarketing", options(), nil, upload, t.TempDir(), "job2"); err == nil || !strings.Contains(err.Error(), "multipart file upload") {
		t.Fatalf("path accepted: %v", err)
	}
}
