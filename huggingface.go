package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const defaultHuggingFaceModel = "openai/gpt-oss-120b:cheapest"

type huggingFaceRequest struct {
	Model       string               `json:"model"`
	Messages    []huggingFaceMessage `json:"messages"`
	MaxTokens   int                  `json:"max_tokens"`
	Temperature float64              `json:"temperature"`
}

type huggingFaceMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type huggingFaceResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
	Error json.RawMessage `json:"error"`
}

// processByHuggingFace is deliberately a last-resort path for requests that do
// not match an evuedit module.
func processByHuggingFace(query, model, token, routerNote string, stdout io.Writer) error {
	return processByHuggingFaceWithUsage(query, model, token, routerNote, stdout, nil)
}

func processByHuggingFaceWithUsage(query, model, token, routerNote string, stdout io.Writer, usage *plannerUsageRecorder) error {
	if token == "" {
		if strings.TrimSpace(routerNote) != "" {
			fmt.Fprintln(stdout, strings.TrimSpace(routerNote))
		}
		fmt.Fprintln(stdout, "No evuedit module matched. Set HF_TOKEN with Inference Providers permission to enable the processByHuggingFace fallback.")
		return nil
	}
	if strings.TrimSpace(model) == "" {
		model = defaultHuggingFaceModel
	}
	requestBody := huggingFaceRequest{
		Model: model,
		Messages: []huggingFaceMessage{
			{Role: "system", Content: "You are the low-priority general assistant fallback for evuedit. No evuedit CLI module was suitable. Answer the user's request directly and preserve its requested output format. If JSON is requested, return one complete valid JSON value without Markdown or surrounding prose. Do not claim to have run commands or changed files."},
			{Role: "user", Content: query},
		},
		MaxTokens:   4096,
		Temperature: 0.2,
	}
	body, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("encode Hugging Face request: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://router.huggingface.co/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Hugging Face request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("call Hugging Face Inference Providers: %w", err)
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("read Hugging Face response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		usage.recordHuggingFace(0, 0)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("Hugging Face returned %s; check HF_TOKEN and enable Inference Providers permission", resp.Status)
		}
		return fmt.Errorf("Hugging Face Inference Providers returned %s: %s", resp.Status, strings.TrimSpace(string(responseBody)))
	}
	var result huggingFaceResponse
	if err := json.Unmarshal(responseBody, &result); err != nil {
		usage.recordHuggingFace(0, 0)
		return fmt.Errorf("decode Hugging Face response: %w", err)
	}
	usage.recordHuggingFace(result.Usage.PromptTokens, result.Usage.CompletionTokens)
	if len(result.Choices) == 0 {
		if len(result.Error) > 0 && string(result.Error) != "null" {
			return fmt.Errorf("Hugging Face inference error: %s", strings.TrimSpace(string(result.Error)))
		}
		return errors.New("Hugging Face response did not contain a completion")
	}
	answer := strings.TrimSpace(result.Choices[0].Message.Content)
	if answer == "" {
		return errors.New("Hugging Face returned an empty completion")
	}
	if result.Choices[0].FinishReason == "length" {
		return fmt.Errorf("Hugging Face fallback reached its %d-token output limit and returned an incomplete response; shorten the request or use a tool-backed workflow", requestBody.MaxTokens)
	}
	fmt.Fprintf(stdout, "Fallback tool: processByHuggingFace (model: %s)\n%s\n", model, answer)
	return nil
}
