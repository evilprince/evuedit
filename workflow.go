package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	workflowModuleName = "workflow"
	maxWorkflowSteps   = 5
)

var workflowModules = map[string]bool{
	"evubgrm":    true,
	"evufilters": true,
	"evuthumb":   true,
	"evumotion":  true,
	"preset":     true,
}

type workflowStepSpec struct {
	Agent     string                     `json:"agent"`
	Module    string                     `json:"module"`
	InputFrom string                     `json:"inputFrom"`
	Arguments map[string]json.RawMessage `json:"arguments"`
}

type workflowExecutionStep struct {
	Agent      string   `json:"agent"`
	ID         string   `json:"id"`
	Module     string   `json:"module"`
	Args       []string `json:"args"`
	OutputPath string   `json:"outputPath"`
}

type workflowExecution struct {
	Steps []workflowExecutionStep `json:"steps"`
}

func isNullOption(raw json.RawMessage) bool {
	return len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func (s *jobService) prepareWorkflow(raw json.RawMessage, uploadedInput, jobID string) (workflowExecution, error) {
	var request struct {
		Steps []workflowStepSpec `json:"steps"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return workflowExecution{}, fmt.Errorf("workflow options must contain a valid steps array: %w", err)
	}
	if len(request.Steps) < 2 || len(request.Steps) > maxWorkflowSteps {
		return workflowExecution{}, fmt.Errorf("workflow must contain between 2 and %d steps", maxWorkflowSteps)
	}
	if uploadedInput == "" {
		return workflowExecution{}, errors.New("workflow requires one input asset uploaded as the file field")
	}
	currentInput := uploadedInput
	currentExt := strings.ToLower(filepath.Ext(uploadedInput))
	execution := workflowExecution{Steps: make([]workflowExecutionStep, 0, len(request.Steps))}
	for index, step := range request.Steps {
		if !workflowModules[step.Module] {
			return workflowExecution{}, fmt.Errorf("module %q is not supported in workflows", step.Module)
		}
		expectedAgent := agentForWorkflowModule(step.Module)
		if step.Agent != expectedAgent {
			return workflowExecution{}, fmt.Errorf("workflow step %d module %q must use the %q agent", index+1, step.Module, expectedAgent)
		}
		wantInputFrom := "previous"
		if index == 0 {
			wantInputFrom = "input"
		}
		if step.InputFrom != wantInputFrom {
			return workflowExecution{}, fmt.Errorf("workflow step %d inputFrom must be %q", index+1, wantInputFrom)
		}
		definition := s.modules[step.Module]
		if definition.Name == "" || !toolRequiresProperty(definition, "file") {
			return workflowExecution{}, fmt.Errorf("module %q does not accept a file input", step.Module)
		}
		if !workflowInputCompatible(step.Module, currentExt) {
			return workflowExecution{}, fmt.Errorf("workflow step %d module %q does not accept %s input", index+1, step.Module, workflowAssetKind(currentExt))
		}
		moduleTool, ok := s.tools[step.Module].(ContextTool)
		if !ok || moduleTool == nil {
			return workflowExecution{}, fmt.Errorf("module %q cannot run as a workflow step", step.Module)
		}
		options := make(map[string]json.RawMessage, len(step.Arguments)+2)
		if err := validateWorkflowArguments(definition, step.Arguments, index+1); err != nil {
			return workflowExecution{}, err
		}
		if step.Module == "evufilters" {
			var filter string
			_ = json.Unmarshal(step.Arguments["filter"], &filter)
			if filter == "all" {
				return workflowExecution{}, fmt.Errorf("workflow step %d cannot use filter=all because it creates multiple outputs", index+1)
			}
		}
		for key, value := range step.Arguments {
			if isUploadOption(key) {
				if !isNullOption(value) {
					return workflowExecution{}, fmt.Errorf("workflow step %d must not provide file paths or auxiliary uploads in arguments", index+1)
				}
				continue
			}
			if key == "output_dir" && !isNullOption(value) {
				return workflowExecution{}, errors.New("workflow output directories are managed by the server")
			}
			if key == "output" {
				continue
			}
			options[key] = append(json.RawMessage(nil), value...)
		}
		extension := workflowOutputExtension(step.Module, options, currentExt)
		outputName := fmt.Sprintf("workflow-step-%02d%s", index+1, extension)
		options["output"], _ = json.Marshal(outputName)
		args, err := buildJobArgs(step.Module, options, map[string]string{"file": currentInput}, definition, s.outputDir, jobID)
		if err != nil {
			return workflowExecution{}, fmt.Errorf("workflow step %d (%s): %w", index+1, step.Module, err)
		}
		outputPath := filepath.Join(s.outputDir, jobID+"-"+outputName)
		execution.Steps = append(execution.Steps, workflowExecutionStep{
			ID: fmt.Sprintf("step-%d", index+1), Agent: step.Agent, Module: step.Module, Args: args, OutputPath: outputPath,
		})
		currentInput = outputPath
		currentExt = extension
	}
	return execution, nil
}

func validateWorkflowArguments(definition plannerTool, arguments map[string]json.RawMessage, stepNumber int) error {
	if definition.Name == "image_to_video" {
		return fmt.Errorf("workflow step %d: image_to_video is not supported in workflows yet; submit it as its own job", stepNumber)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(definition.Parameters, &schema); err != nil {
		return fmt.Errorf("workflow step %d has an invalid module schema", stepNumber)
	}
	for key, raw := range arguments {
		propertyRaw, ok := schema.Properties[key]
		if !ok {
			return fmt.Errorf("workflow step %d does not support argument %q", stepNumber, key)
		}
		if isUploadOption(key) {
			if !isNullOption(raw) {
				return fmt.Errorf("workflow step %d argument %q must be null; this workflow supports one initial file only", stepNumber, key)
			}
			continue
		}
		if key == "input_dir" || key == "output" || key == "output_dir" {
			if !isNullOption(raw) {
				return fmt.Errorf("workflow step %d argument %q is managed by the server", stepNumber, key)
			}
			continue
		}
		var property struct {
			Type      json.RawMessage   `json:"type"`
			Enum      []json.RawMessage `json:"enum"`
			Minimum   *float64          `json:"minimum"`
			Maximum   *float64          `json:"maximum"`
			MinLength *int              `json:"minLength"`
			MaxLength *int              `json:"maxLength"`
		}
		if err := json.Unmarshal(propertyRaw, &property); err != nil {
			return fmt.Errorf("workflow step %d argument %q has an invalid schema", stepNumber, key)
		}
		var value any
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return fmt.Errorf("workflow step %d argument %q is invalid JSON", stepNumber, key)
		}
		if !workflowValueMatchesType(value, property.Type) {
			return fmt.Errorf("workflow step %d argument %q has the wrong type", stepNumber, key)
		}
		if len(property.Enum) > 0 {
			encoded, _ := json.Marshal(value)
			matched := false
			for _, candidate := range property.Enum {
				var candidateValue any
				candidateDecoder := json.NewDecoder(strings.NewReader(string(candidate)))
				candidateDecoder.UseNumber()
				_ = candidateDecoder.Decode(&candidateValue)
				candidateJSON, _ := json.Marshal(candidateValue)
				if bytes.Equal(encoded, candidateJSON) {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("workflow step %d argument %q is not an allowed value", stepNumber, key)
			}
		}
		if number, ok := workflowNumber(value); ok {
			if property.Minimum != nil && number < *property.Minimum || property.Maximum != nil && number > *property.Maximum {
				return fmt.Errorf("workflow step %d argument %q is outside its allowed range", stepNumber, key)
			}
		}
		if text, ok := value.(string); ok {
			if property.MinLength != nil && len([]rune(text)) < *property.MinLength || property.MaxLength != nil && len([]rune(text)) > *property.MaxLength {
				return fmt.Errorf("workflow step %d argument %q has an invalid length", stepNumber, key)
			}
		}
	}
	for _, key := range schema.Required {
		if key == "file" || key == "input_dir" || key == "output" || key == "output_dir" {
			continue
		}
		if _, ok := arguments[key]; !ok {
			return fmt.Errorf("workflow step %d is missing required argument %q", stepNumber, key)
		}
	}
	return nil
}

func workflowValueMatchesType(value any, raw json.RawMessage) bool {
	var types []string
	if err := json.Unmarshal(raw, &types); err != nil {
		var one string
		if err := json.Unmarshal(raw, &one); err != nil {
			return true
		}
		types = []string{one}
	}
	for _, kind := range types {
		switch kind {
		case "null":
			if value == nil {
				return true
			}
		case "string":
			if _, ok := value.(string); ok {
				return true
			}
		case "boolean":
			if _, ok := value.(bool); ok {
				return true
			}
		case "number":
			if _, ok := workflowNumber(value); ok {
				return true
			}
		case "integer":
			if number, ok := workflowNumber(value); ok && math.Trunc(number) == number {
				return true
			}
		case "array":
			if _, ok := value.([]any); ok {
				return true
			}
		case "object":
			if _, ok := value.(map[string]any); ok {
				return true
			}
		}
	}
	return false
}

func workflowNumber(value any) (float64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	parsed, err := number.Float64()
	return parsed, err == nil
}

func workflowOutputExtension(module string, options map[string]json.RawMessage, inputExtension string) string {
	switch module {
	case "evumotion", "preset":
		return ".mp4"
	case "evubgrm":
		return ".png"
	case "evuthumb":
		return ".jpg"
	case "evufilters":
		var format string
		_ = json.Unmarshal(options["format"], &format)
		switch strings.ToLower(format) {
		case "jpg", "jpeg":
			return ".jpg"
		case "png":
			return ".png"
		case "webp":
			return ".webp"
		}
	}
	if inputExtension == "" {
		return ".png"
	}
	return inputExtension
}

func agentForWorkflowModule(module string) string {
	switch module {
	case "preset", "evumotion":
		return "video"
	case "evuinference":
		return "inference"
	case "evumarketing":
		return "evumarketing"
	case "evubgrm", "evufilters", "evuthumb", "evuads":
		return "image"
	default:
		return ""
	}
}

func workflowInputCompatible(module, extension string) bool {
	return workflowAssetKind(extension) == workflowModuleInputKind(module)
}

func workflowModuleInputKind(module string) string {
	if module == "preset" {
		return "video"
	}
	if workflowModules[module] {
		return "image"
	}
	return "unknown"
}

func workflowModuleOutputKind(module string) string {
	if module == "evumotion" || module == "preset" {
		return "video"
	}
	if workflowModules[module] {
		return "image"
	}
	return "unknown"
}

func workflowAssetKind(extension string) string {
	switch strings.ToLower(extension) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return "image"
	case ".mp4", ".mov", ".m4v", ".mkv", ".webm":
		return "video"
	default:
		return "unknown"
	}
}

func (s *jobService) runWorkflowJob(job *serverJob, stdout, stderr io.Writer) error {
	data, err := os.ReadFile(filepath.Join(job.workspace, "workflow.json"))
	if err != nil {
		return fmt.Errorf("read workflow plan: %w", err)
	}
	var workflow workflowExecution
	if err := json.Unmarshal(data, &workflow); err != nil || len(workflow.Steps) < 2 {
		return errors.New("stored workflow plan is invalid")
	}
	var previousOutput string
	for index, step := range workflow.Steps {
		if job.ctx.Err() != nil {
			return job.ctx.Err()
		}
		job.publishStep("step_started", index+1, step.ID, step.Agent, step.Module, "Step started")
		tool, ok := s.tools[step.Module].(ContextTool)
		if !ok {
			return fmt.Errorf("workflow step %d module %q is unavailable", index+1, step.Module)
		}
		if err := tool.RunContext(job.ctx, step.Args, stdout, stderr); err != nil {
			job.publishStep("step_failed", index+1, step.ID, step.Agent, step.Module, err.Error())
			return fmt.Errorf("workflow step %d (%s) failed: %w", index+1, step.Module, err)
		}
		info, err := os.Stat(step.OutputPath)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("workflow step %d (%s) completed without its expected output", index+1, step.Module)
		}
		job.publishStep("step_succeeded", index+1, step.ID, step.Agent, step.Module, "Step completed")
		if previousOutput != "" {
			_ = os.Remove(previousOutput)
		}
		previousOutput = step.OutputPath
	}
	return nil
}

func (j *serverJob) publishStep(eventType string, index int, stepID, agent, module, message string) {
	j.mu.Lock()
	j.eventSequence++
	event := jobEvent{
		ID: j.eventSequence, JobID: j.id, Type: eventType, At: time.Now().UTC(), State: j.state,
		Message: message, StepIndex: index, StepID: stepID, Agent: agent, Module: module,
	}
	j.events = append(j.events, event)
	if len(j.events) > 128 {
		j.events = append([]jobEvent(nil), j.events[len(j.events)-128:]...)
	}
	for subscriber := range j.subscribers {
		select {
		case subscriber <- event:
		default:
		}
	}
	j.mu.Unlock()
}
