package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestModulesForPlannerAgent(t *testing.T) {
	tests := []struct {
		name    string
		agent   string
		allowed []plannerModule
		want    []string
	}{
		{name: "image includes image modules", agent: "image", allowed: plannerModules, want: []string{"evufilters", "evubgrm", "evuthumb", "evuads"}},
		{name: "video includes video modules", agent: "video", allowed: plannerModules, want: []string{"preset", "evumotion"}},
		{name: "inference is a separate agent", agent: "inference", allowed: plannerModules, want: []string{"evubgrm", "evuinference"}},
		{name: "module list narrows agent", agent: "image", allowed: []plannerModule{plannerModules[3], plannerModules[4]}, want: []string{"evuthumb"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotModules, err := modulesForPlannerAgent(tt.agent, tt.allowed)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(gotModules))
			for _, module := range gotModules {
				got = append(got, module.Name)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("modulesForPlannerAgent() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestModulesForPlannerAgentRejectsUnknownOrEmptySelection(t *testing.T) {
	if _, err := modulesForPlannerAgent("social", plannerModules); err == nil {
		t.Fatal("expected unknown agent error")
	}
	if _, err := modulesForPlannerAgent("video", []plannerModule{plannerModules[3]}); err == nil {
		t.Fatal("expected empty agent/module intersection error")
	}
}

func TestModulesForPlannerAgentsCombinesAndDeduplicatesAgents(t *testing.T) {
	gotModules, err := modulesForPlannerAgents([]string{" IMAGE ", "video", "image"}, plannerModules)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(gotModules))
	for _, module := range gotModules {
		got = append(got, module.Name)
	}
	want := []string{"preset", "evufilters", "evubgrm", "evuthumb", "evumotion", "evuads"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("modulesForPlannerAgents() = %#v, want %#v", got, want)
	}
}

func TestModulesForPlannerAgentsRejectsUnknownAgentInList(t *testing.T) {
	if _, err := modulesForPlannerAgents([]string{"image", "social"}, plannerModules); err == nil {
		t.Fatal("expected unknown agent error")
	}
}

func TestPlannerAdvertisesInferenceAsSeparateCapabilityAgent(t *testing.T) {
	t.Setenv("HF_TOKEN", "test-token")
	available, err := selectPlannerModules("")
	if err != nil {
		t.Fatal(err)
	}
	if got := plannerAgentForModule("evuinference"); got != "inference" {
		t.Fatalf("plannerAgentForModule(evuinference) = %q, want inference", got)
	}
	if containsString(plannerAgentModules("image", available), "evuinference") {
		t.Fatal("inference module must not be owned by the image agent")
	}
	description := plannerAgentDescriptions(available)
	for _, want := range []string{"- inference:", "generate_image", "text-to-image", "prompt"} {
		if !strings.Contains(description, want) {
			t.Errorf("planner inference description missing %q", want)
		}
	}
	for _, secretOrRoute := range []string{"HF_TOKEN", "fal-ai/flux/schnell", "black-forest-labs/FLUX.1-schnell"} {
		if strings.Contains(description, secretOrRoute) {
			t.Errorf("planner description unexpectedly includes provider details %q", secretOrRoute)
		}
	}
}

func TestSelectedModuleCanChooseImageAndInferenceTogether(t *testing.T) {
	response := plannerResponse{Output: []plannerOutput{{Type: "function_call", Name: "select_evuedit_module", Arguments: `{"module":"evuthumb","agents":["image","inference"],"additional_modules":[],"reason":"generate and format the requested asset"}`}}}
	selection, found, err := selectedModule(response, plannerModules)
	if err != nil {
		t.Fatal(err)
	}
	if !found || selection.Module != "evuthumb" || !reflect.DeepEqual(selection.Agents, []string{"image", "inference"}) {
		t.Fatalf("selectedModule() = %#v, found=%v; want image+inference selection", selection, found)
	}
}

func TestSelectedModuleRequiresAgentToOwnEverySelectedModule(t *testing.T) {
	response := plannerResponse{Output: []plannerOutput{{Type: "function_call", Name: "select_evuedit_module", Arguments: `{"module":"evuthumb","agents":["inference"],"additional_modules":[],"reason":"test"}`}}}
	if _, _, err := selectedModule(response, plannerModules); err == nil {
		t.Fatal("expected selected agent/module ownership validation error")
	}
}

func plannerAgentModules(agent string, available []plannerModule) []string {
	modules, err := modulesForPlannerAgents([]string{agent}, available)
	if err != nil {
		return nil
	}
	result := make([]string, 0, len(modules))
	for _, module := range modules {
		result = append(result, module.Name)
	}
	return result
}

func TestPlannerKnowsDamageModule(t *testing.T) {
	if got := plannerAgentForModule("evudamage"); got != "damage" {
		t.Fatalf("agent for evudamage = %q, want damage", got)
	}
	tools, err := loadPlannerTools("evudamage")
	if err != nil || len(tools) != 1 || tools[0].Name != "detect_vehicle_damage" {
		t.Fatalf("loadPlannerTools(evudamage) = %v, %v", tools, err)
	}
	var out strings.Builder
	call := plannerOutput{Name: "detect_vehicle_damage", Arguments: `{"file":"/tmp/car.jpg","input_dir":null,"output":"car1","conf":0.2}`}
	if err := printSuggestion(&out, call); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Suggested agent: damage", "Suggested module: evudamage", "evuedit --module evudamage --conf '0.2' --file '/tmp/car.jpg' --output 'car1'"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("suggestion missing %q:\n%s", want, out.String())
		}
	}
}
