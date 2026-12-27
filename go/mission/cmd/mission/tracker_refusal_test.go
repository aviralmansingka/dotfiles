package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestDoctorShowsTheFullTrackerRefusal(t *testing.T) {
	s, gh := liveFixture(t)
	doctorEnv(t, os.Getenv("MISSION_BUS"))
	value := "model:" + strings.Repeat("example-vendor-very-long-model-name-", 2)
	gh.RefuseNext("POST issues", 1, http.StatusUnprocessableEntity, map[string]any{
		"message": "Validation Failed",
		"errors":  []map[string]any{{"resource": "Label", "field": "name", "code": "invalid", "value": value}},
	})
	general(t, s, "define", "dotfiles/tracked", "--file", testBrief(t, trackedBrief))
	want := `github: POST /issues: 422 Unprocessable Entity: Validation Failed: Label name invalid: "` + value + `"`
	code, out := runDoctorCommand(t)
	if code != 1 || !strings.Contains(strings.Join(strings.Fields(out), " "), want) {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
	if !strings.Contains(out, "FAIL  trackers") {
		t.Fatalf("doctor did not report the tracker:\n%s", out)
	}
}
