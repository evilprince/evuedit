package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkflowPlannerAcceptsImageToVideoStepsWithAgents(t *testing.T) {
	steps := []map[string]string{
		{"agent": "image", "module": "evubgrm", "inputFrom": "input", "arguments": `{"file":null,"input_dir":null,"output":null,"model":"birefnet-general","alpha_matting":null,"decontaminate":true}`},
		{"agent": "video", "module": "evumotion", "inputFrom": "previous", "arguments": `{"template":"food-promo","platform":"instagram","file":null,"input_dir":null,"foreground":null,"headline":"NEW ARRIVAL","output":null}`},
	}
	encoded, err := json.Marshal(map[string]any{"steps": steps})
	if err != nil {
		t.Fatal(err)
	}
	response := plannerResponse{Output: []plannerOutput{{Type: "function_call", Name: "create_evuedit_workflow", Arguments: string(encoded)}}}
	got, found, err := workflowPlanFromResponse(response, workflowPlannerModules(plannerModules))
	if err != nil {
		t.Fatal(err)
	}
	if !found || len(got) != 2 {
		t.Fatalf("workflowPlanFromResponse() found=%v steps=%d, want found with 2 steps", found, len(got))
	}
	if got[0].Agent != "image" || got[1].Agent != "video" || got[1].InputFrom != "previous" {
		t.Fatalf("workflow steps lost agent or handoff metadata: %#v", got)
	}
}

func TestWorkflowPlannerRejectsAgentModuleMismatch(t *testing.T) {
	response := workflowPlannerResponse(t,
		`{"agent":"video","module":"evubgrm","inputFrom":"input","arguments":"{}"}`,
		`{"agent":"video","module":"evumotion","inputFrom":"previous","arguments":"{}"}`,
	)
	_, found, err := workflowPlanFromResponse(response, workflowPlannerModules(plannerModules))
	if !found || err == nil || !strings.Contains(err.Error(), `must use the "image" agent`) {
		t.Fatalf("workflowPlanFromResponse() found=%v err=%v, want image agent mismatch", found, err)
	}
}

func TestWorkflowPlannerRejectsIncompatibleMediaHandoff(t *testing.T) {
	response := workflowPlannerResponse(t,
		`{"agent":"image","module":"evubgrm","inputFrom":"input","arguments":"{\"file\":null,\"input_dir\":null,\"output\":null,\"model\":\"birefnet-general\",\"alpha_matting\":null,\"decontaminate\":true}"}`,
		`{"agent":"video","module":"evumotion","inputFrom":"previous","arguments":"{\"template\":\"food-promo\",\"platform\":\"instagram\",\"file\":null,\"input_dir\":null,\"foreground\":null,\"headline\":\"NEW ARRIVAL\",\"output\":null}"}`,
		`{"agent":"image","module":"evufilters","inputFrom":"previous","arguments":"{\"filter\":\"warm\",\"file\":null,\"input_dir\":null,\"output\":null}"}`,
	)
	_, found, err := workflowPlanFromResponse(response, workflowPlannerModules(plannerModules))
	if !found || err == nil || !strings.Contains(err.Error(), "cannot consume the previous video output") {
		t.Fatalf("workflowPlanFromResponse() found=%v err=%v, want incompatible media handoff", found, err)
	}
}

func TestWorkflowSubmissionValidatesAgentAndInputSequence(t *testing.T) {
	service := newJobService(serverOptions{dataDir: t.TempDir()})
	valid := `{"steps":[{"agent":"image","module":"evubgrm","inputFrom":"input","arguments":{"file":null,"input_dir":null,"output":null,"model":"birefnet-general","alpha_matting":null,"decontaminate":true}},{"agent":"video","module":"evumotion","inputFrom":"previous","arguments":{"template":"food-promo","platform":"instagram","file":null,"input_dir":null,"foreground":null,"headline":"NEW ARRIVAL","output":null}}]}`
	prepared, err := service.prepareWorkflow(json.RawMessage(valid), "/tmp/input.jpg", "job-test")
	if err != nil {
		t.Fatal(err)
	}
	if len(prepared.Steps) != 2 || prepared.Steps[0].Agent != "image" || prepared.Steps[1].Agent != "video" {
		t.Fatalf("prepareWorkflow() returned unexpected step ownership: %#v", prepared.Steps)
	}

	wrongAgent := strings.Replace(valid, `"agent":"image"`, `"agent":"video"`, 1)
	if _, err := service.prepareWorkflow(json.RawMessage(wrongAgent), "/tmp/input.jpg", "job-test"); err == nil {
		t.Fatal("expected agent/module mismatch to be rejected")
	}
	wrongInput := strings.Replace(valid, `"inputFrom":"previous"`, `"inputFrom":"input"`, 1)
	if _, err := service.prepareWorkflow(json.RawMessage(wrongInput), "/tmp/input.jpg", "job-test"); err == nil {
		t.Fatal("expected invalid inputFrom sequence to be rejected")
	}
}

func workflowPlannerResponse(t *testing.T, steps ...string) plannerResponse {
	t.Helper()
	items := make([]map[string]string, 0, len(steps))
	for _, step := range steps {
		var item map[string]string
		if err := json.Unmarshal([]byte(step), &item); err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	encoded, err := json.Marshal(map[string]any{"steps": items})
	if err != nil {
		t.Fatal(err)
	}
	return plannerResponse{Output: []plannerOutput{{Type: "function_call", Name: "create_evuedit_workflow", Arguments: string(encoded)}}}
}
