package main

import "testing"

func TestBaseModelID(t *testing.T) {
	for model, want := range map[string]string{
		"deepseek-ai/DeepSeek-V4-Pro-0813:cheapest": "deepseek-ai/DeepSeek-V4-Pro-0813",
		"Qwen/Qwen2.5-72B-Instruct":                 "Qwen/Qwen2.5-72B-Instruct",
		"org/model:anything":                        "org/model:anything",
	} {
		if got := baseModelID(inferenceCapability{Task: "text-generation", Model: model}); got != want {
			t.Fatalf("baseModelID(%q) = %q, want %q", model, got, want)
		}
	}
	if got := baseModelID(inferenceCapability{Task: "text-to-image", Model: "org/model:cheapest"}); got != "org/model:cheapest" {
		t.Fatalf("image models keep their ID, got %q", got)
	}
}
