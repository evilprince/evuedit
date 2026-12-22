package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	imageToVideoTask     = "image-to-video"
	videoPollInterval    = 2 * time.Second
	minVideoDuration     = 4
	maxVideoDuration     = 15
	defaultVideoDuration = 5
)

var videoQueuePathPattern = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,500}$`)

// allowedVideoURL accepts only HTTPS downloads from the provider's file hosts.
func allowedVideoURL(target *url.URL) bool {
	if target.Scheme != "https" || target.User != nil {
		return false
	}
	host := strings.ToLower(target.Hostname())
	return host == "fal.media" || strings.HasSuffix(host, ".fal.media") || host == "storage.googleapis.com"
}

// videoPrompt adds the model's trigger word when the prompt does not have it.
func videoPrompt(capability inferenceCapability, prompt string) string {
	prompt = strings.TrimSpace(prompt)
	if capability.TriggerWord == "" || strings.Contains(prompt, capability.TriggerWord) {
		return prompt
	}
	return capability.TriggerWord + ", " + prompt
}

// generateVideo runs a fal-ai queue job through the Hugging Face router: submit
// once, poll until it finishes, then download the video. The submit is never
// retried, because each accepted submit is a billed job.
func (provider huggingFaceInferenceProvider) generateVideo(parent context.Context, capability inferenceCapability, request inferenceRequest) (inferenceResult, error) {
	if provider.client == nil {
		provider.client = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(capability.Limits.TimeoutSeconds)*time.Second)
	defer cancel()

	duration := request.Duration
	if duration == 0 {
		duration = defaultVideoDuration
	}
	payload := map[string]any{
		"prompt":                videoPrompt(capability, request.Prompt),
		"image_url":             "data:" + http.DetectContentType(request.Image) + ";base64," + base64.StdEncoding.EncodeToString(request.Image),
		"duration":              duration,
		"enable_safety_checker": true,
	}
	if capability.Resolution != "" {
		payload["resolution"] = capability.Resolution
	}
	if capability.LoraWeights != "" {
		payload["loras"] = []map[string]any{{"path": "https://huggingface.co/" + capability.Model + "/resolve/main/" + capability.LoraWeights, "scale": 1.0}}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return inferenceResult{}, fmt.Errorf("encode video request: %w", err)
	}

	base := strings.TrimRight(provider.routerURL, "/") + "/" + url.PathEscape(capability.Provider)
	const queue = "?_subdomain=queue"
	started := time.Now()
	var submitted struct {
		RequestID   string `json:"request_id"`
		ResponseURL string `json:"response_url"`
		Status      string `json:"status"`
	}
	if err := provider.queueJSON(ctx, http.MethodPost, base+"/"+strings.TrimLeft(capability.ProviderModelID, "/")+queue, body, &submitted); err != nil {
		return inferenceResult{}, err
	}
	// Only the path of response_url is used, so the token is never sent to another host.
	parsed, err := url.Parse(submitted.ResponseURL)
	if submitted.RequestID == "" || err != nil || !videoQueuePathPattern.MatchString(parsed.Path) || path.Clean(parsed.Path) != parsed.Path {
		return inferenceResult{}, errors.New("Hugging Face video queue returned an invalid submit response")
	}
	jobID := submitted.RequestID

	interval := provider.pollInterval
	if interval == 0 {
		interval = videoPollInterval
	}
	waitFailed := func(err error) error {
		if errors.Is(err, context.DeadlineExceeded) && parent.Err() == nil {
			return fmt.Errorf("video job %s did not finish within %d seconds; it may still complete and be billed by the provider", jobID, capability.Limits.TimeoutSeconds)
		}
		return fmt.Errorf("video job %s: %w", jobID, err)
	}
	status := submitted.Status
	for status != "COMPLETED" {
		select {
		case <-ctx.Done():
			return inferenceResult{}, waitFailed(ctx.Err())
		case <-time.After(interval):
		}
		var state struct {
			Status string `json:"status"`
		}
		if err := provider.queueJSON(ctx, http.MethodGet, base+parsed.Path+"/status"+queue, nil, &state); err != nil {
			return inferenceResult{}, waitFailed(err)
		}
		status = state.Status
		if status != "IN_QUEUE" && status != "IN_PROGRESS" && status != "COMPLETED" {
			return inferenceResult{}, fmt.Errorf("video job %s ended with status %q", jobID, status)
		}
	}

	var output struct {
		Video struct {
			URL string `json:"url"`
		} `json:"video"`
	}
	if err := provider.queueJSON(ctx, http.MethodGet, base+parsed.Path+queue, nil, &output); err != nil {
		return inferenceResult{}, waitFailed(err)
	}
	video, err := provider.downloadVideo(ctx, output.Video.URL, capability.Limits.MaxOutputBytes)
	if err != nil {
		return inferenceResult{}, fmt.Errorf("video job %s: %w", jobID, err)
	}
	return inferenceResult{Image: video, ContentType: "video/mp4", Provider: capability.Provider, Model: capability.Model, Duration: time.Since(started), RequestID: jobID, EstimatedUSD: capability.EstimatedCost}, nil
}

func (provider huggingFaceInferenceProvider) queueJSON(ctx context.Context, method, endpoint string, body []byte, into any) error {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Hugging Face video request: %w", err)
	}
	token := strings.TrimSpace(os.Getenv("HF_TOKEN"))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := provider.client.Do(req)
	if err != nil {
		return fmt.Errorf("call Hugging Face video queue: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("read Hugging Face video response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message := strings.TrimSpace(string(data))
		if token != "" {
			message = strings.ReplaceAll(message, token, "***REDACTED***")
		}
		if len(message) > 2048 {
			message = message[:2048]
		}
		return fmt.Errorf("Hugging Face video queue returned %s: %s", response.Status, message)
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("parse Hugging Face video response: %w", err)
	}
	return nil
}

// downloadVideo fetches the finished MP4. No credentials are sent with it.
func (provider huggingFaceInferenceProvider) downloadVideo(ctx context.Context, address string, maxBytes int64) ([]byte, error) {
	allowed := provider.allowVideoURL
	if allowed == nil {
		allowed = allowedVideoURL
	}
	target, err := url.Parse(address)
	if address == "" || err != nil || !allowed(target) {
		return nil, errors.New("provider returned a missing or untrusted video URL")
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if !allowed(req.URL) || len(via) >= 3 {
			return errors.New("provider video redirect is not allowed")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, errors.New("invalid video download address")
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, errors.New("download generated video failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("download generated video returned %s", response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read generated video: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("provider video exceeds the configured %d-byte limit", maxBytes)
	}
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return nil, errors.New("provider did not return an MP4 video")
	}
	return data, nil
}
