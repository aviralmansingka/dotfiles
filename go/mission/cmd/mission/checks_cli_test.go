package main

import (
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestChecksListsTheCommandCheck(t *testing.T) {
	v, e := cmdChecks(Args{}, nil)
	must(t, e)
	presets, ok := v.([]mission.CheckPreset)
	if !ok {
		t.Fatalf("mission checks returned %T, want []mission.CheckPreset", v)
	}
	listed := false
	for _, c := range presets {
		if c.Name == "cmd:<shell command>" {
			listed = true
		}
	}
	if !listed {
		t.Fatalf("mission checks does not list cmd:<shell command>: %+v", presets)
	}
	if e := mission.Validate(commandCheckMission("cmd:exit 0")); e != nil {
		t.Fatalf("validateMission refused the name mission checks lists: %v", e)
	}
}
