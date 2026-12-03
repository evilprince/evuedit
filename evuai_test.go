package main

import (
	"reflect"
	"testing"
)

func TestModulesForPlannerAgent(t *testing.T) {
	tests := []struct {
		name    string
		agent   string
		allowed []plannerModule
		want    []string
	}{
		{name: "image includes image modules", agent: "image", allowed: plannerModules, want: []string{"evufilters", "evubgrm", "evuthumb", "evuads", "evuinference"}},
		{name: "video includes video modules", agent: "video", allowed: plannerModules, want: []string{"preset", "evumotion"}},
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
