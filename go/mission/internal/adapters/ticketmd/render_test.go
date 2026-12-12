package ticketmd_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/adapters/ticketmd"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
)

func TestProjectedStepNeedsAndCompletion(t *testing.T) {
	var r mission.Record
	if err := yaml.Unmarshal([]byte(`steps:
  - Build
  - {title: Lint, needs: []}
  - {title: Sign, needs: [S01, S02]}
  - Publish
`), &r.Mission); err != nil {
		t.Fatal(err)
	}
	mission.NormalizeMission(&r.Mission)
	r.State.Steps = map[string]mission.StepState{
		"S01": {Status: "merged"}, "S02": {Status: "passed"},
		"S03": {Status: "running"}, "S04": {Status: "pending"},
	}
	body := ticketmd.Body(tracker.Project(r), "")
	for _, want := range []string{
		"- [x] **S01 · Build**\n  - Crew:",
		"- [x] **S02 · Lint**\n  - Crew:",
		"- [ ] **S03 · Sign**\n  - Needs: S01, S02",
		"- [ ] **S04 · Publish**\n  - Needs: S03",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestRenderGolden(t *testing.T) {
	golden := func(name, got string) {
		t.Helper()
		want, err := os.ReadFile("testdata/" + name + ".golden")
		if err != nil {
			t.Fatal(err)
		}
		if got+"\n" != string(want) {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, want)
		}
	}
	const lint = "advisory:cmd:go vet ./... | tee report"
	r := tracker.Record{
		Handle: "demo/release", Title: "Release", State: "running", SpecHash: "sha256:abc",
		Goal:   "Let users install a signed build.",
		Body:   "# Brief\nPrivate preface\n## Depends on\n- demo/signing\n\n## Scope fence\nLinux only.\n\n## Notes\nPrivate notes",
		Labels: mission.Labels{"retry": "1 of 3", "current_step": "S02", "captain": "captain-release", "last_result": "S01 passed"},
		Steps: []tracker.Step{
			{ID: "S01", Title: "Build", State: "passed", Instructions: "Compile the CLI.", Acceptance: "Binary starts.",
				Labels: mission.Labels{"role": "trooper", "group": "tools", "harness": "pi", "model": "fast"},
				Checks: []string{"nonempty-artifact", "go-test", lint}, Output: "build.md"},
			{ID: "S02", Title: "Sign", State: "running", Instructions: "Sign the binary.", Acceptance: "Signature verifies.",
				Checks: []string{"nonempty-artifact", "json-valid"}, Output: "signature.json"},
		},
		Checkpoints: []tracker.Checkpoint{
			{ID: "C01", After: "S01", Question: "Approve build?", State: "accepted"},
			{ID: "C02", After: "S02", Question: "Ship?", State: "pending"},
		},
	}
	const before, after = "Handwritten introduction.\n\n", "\n\nHandwritten footer."
	body := ticketmd.Body(r, before+"<!-- mission:begin -->\nobsolete\n<!-- mission:end -->"+after)
	golden("body", body)
	if body != before+ticketmd.Body(r, "")+after || ticketmd.Body(r, body) != body {
		t.Fatal("rendering a second time must replace only the owned block")
	}
	if got := ticketmd.Body(r, "Keep this.\r\n"); !strings.HasPrefix(got, "Keep this.\r\n") || ticketmd.Body(r, got) != got {
		t.Fatal("lost handwritten text on first render")
	}
	claim := tracker.Event{Kind: "claim", Step: "S01", Actor: "trooper-release-1", Harness: "pi", Model: "fast", Machine: "buildbox"}
	completed := claim
	completed.Kind, completed.Briefing, completed.Commit = "step-completed", "Built the CLI.", "123abc4"
	completed.Results = []mission.CheckResult{
		{Check: "nonempty-artifact", Verdict: "passed", Duration: time.Millisecond, Evidence: []mission.Evidence{{Path: "/tmp/check.log", Hash: "sha256:one"}, {Path: "/tmp/build.md", Hash: "sha256:two"}}},
		{Check: "go-test", Verdict: "passed", Duration: 2 * time.Second, Evidence: []mission.Evidence{{Hash: "sha256:three"}}},
		{Check: lint, Verdict: "failed", Duration: time.Second, Summary: "private log contents", Evidence: []mission.Evidence{{Hash: "sha256:four"}}},
	}
	completed.Evidence = []mission.Evidence{{Path: "/tmp/build.md", Hash: "sha256:two"}, {Path: "artifacts/001/report", Hash: "sha256:five"}}
	completed.Excerpt = "Do not print on success"
	golden("completed", ticketmd.Comment(r, completed))
	failed := completed
	failed.Kind, failed.Briefing, failed.Excerpt = "step-failed", "Tests failed.", "open /Users/builder/secret: permission denied\nexit 1"
	failed.Results[1].Verdict = "failed"
	failed.Results[2] = mission.CheckResult{Check: lint, Verdict: "blocked"}
	golden("failed", ticketmd.Comment(r, failed))
	events := []tracker.Event{
		{Kind: "define"}, {Kind: "start"}, claim,
		{Kind: "checkpoint-decided", Checkpoint: "C01", Decision: "accept", Note: "Looks good.", EvidenceHash: "sha256:two"},
		{Kind: "stop", Note: "Pause signing."}, {Kind: "resume"}, {Kind: "retry"}, {Kind: "succeeded"},
		{Kind: "failed", Briefing: "Signing failed."}, {Kind: "canceled"},
	}
	var comments []string
	for _, event := range events {
		comments = append(comments, ticketmd.Comment(r, event))
	}
	golden("events", strings.Join(comments, "\n\n---\n\n"))
	if ticketmd.Comment(r, tracker.Event{Kind: "update"}) != "" {
		t.Fatal("status updates must not post comments")
	}
}
