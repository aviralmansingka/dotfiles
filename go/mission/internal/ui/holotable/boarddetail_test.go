package holotable_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	ui "mission.local/prototype/internal/ui/holotable"
)

func TestBoardDetail(t *testing.T) {
	_, src, _ := seededBoard(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	r, err := src.Vault.Create(mission.Mission{Repo: "repo", Slug: "detail", Steps: []mission.Step{{ID: "S01", Title: "Review card", Instructions: "Inspect files", Acceptance: "No changes", Checks: []string{"cmd:run", "advisory:cmd:lint"}}}, Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Ship it?"}}})
	check(err)
	post := func(re int64, author, text string, labels map[string]string) int64 {
		out, err := src.Bus.Post(t.Context(), bus.PostInput{Channel: "m/" + r.Handle, Author: author, Re: re, Text: text, Labels: labels})
		check(err)
		return out.Message.ID
	}
	root := post(0, "me/captain-detail", "Detail", map[string]string{"kind": "thread", "step": "S01"})
	post(root, "me/trooper-detail-1", "Test report", map[string]string{"evidence.1.path": "report.txt", "step": "S01", "kind": "progress"})
	post(root, "me/commander", "The logs agree", map[string]string{"kind": "summary", "step": "S01", "checkpoint": "C01"})
	write := func(rel, text string) string {
		p, err := src.Vault.Path("repo", "detail", rel)
		check(err)
		check(os.MkdirAll(filepath.Dir(p), 0700))
		check(os.WriteFile(p, []byte(text), 0600))
		return p
	}
	const log = "artifacts/001/checks/v1/run.log"
	logPath := write(log, "check failed")
	const brief = "artifacts/001/step-01.md"
	write(brief, "## Outcome\nFirst briefing")
	_, err = src.Vault.Update(r.Handle, "seed", func(r *mission.Record) error {
		s := &r.State
		s.Status, s.Current = "running", "S01"
		s.Ticket = &mission.Ticket{URL: "https://issues.test/12"}
		s.Steps["S01"] = mission.StepState{Status: "running", Attempt: "second", Attempts: 2, ThreadID: root}
		s.Attempts = []mission.Attempt{
			{ID: "first", Sequence: 1, Step: "S01", Agent: "trooper-detail-1", Machine: "mac", Harness: "pi", Model: "alpha", Started: "2026-01-01T01:00:00Z", Ended: "2026-01-01T02:00:00Z", Status: "failed", Artifact: brief, Briefing: true, Verifications: []mission.Verification{{ID: "v1", Results: []mission.CheckResult{{Check: "cmd:run", Verdict: "failed", Summary: "missing file", Evidence: []mission.Evidence{{Path: log}}}}}}},
			{ID: "second", Sequence: 2, Step: "S01", Agent: "judge-detail-2", Harness: "claude", Model: "beta", Status: "running"},
		}
		s.Checkpoints["C01"] = mission.CheckState{Status: "accepted", Actor: "me", Note: "Looks good"}
		s.Decisions = []mission.Decision{{Checkpoint: "C01", Decision: "accept", Actor: "me", Note: "Looks good"}}
		return nil
	})
	check(err)
	m := ui.OpenTestBoard(t, src.Bus, src, src.Now)
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 90})
	ui.PressBoard(m, "enter")
	frame := ansi.Strip(m.Render())
	for _, want := range []string{"Inspect files", "No changes", "required", "cmd:run", "advisory", "cmd:lint", "first", "trooper-detail-1", "alpha", "mac", "2026-01-01T01:00:00Z", "2026-01-01T02:00:00Z", "failed", "First briefing", "missing file", "second", "judge-detail-2", "claude", "beta", "ended", "—", "report.txt", "C01", "Ship it?", "The logs agree", "Looks good", "1 of 2", "https://issues.test/12", "history"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("missing %q:\n%s", want, frame)
		}
	}
	if !strings.Contains(frame, "ended  —") || !strings.Contains(frame, "briefing —") {
		t.Fatalf("no dash for missing run fields:\n%s", frame)
	}
	ui.RunTestPager(m)
	seen := filepath.Join(t.TempDir(), "seen")
	pager := filepath.Join(t.TempDir(), "pager")
	check(os.WriteFile(pager, []byte("#!/bin/sh\nprintf '%s' \"$1\" > \"$SEEN\"\n"), 0700))
	t.Setenv("PAGER", pager)
	t.Setenv("SEEN", seen)
	for range 90 {
		if strings.Contains(ansi.Strip(m.Render()), "enter log") {
			break
		}
		ui.PressBoard(m, "j")
	}
	ui.PressBoard(m, "enter")
	got, err := os.ReadFile(seen)
	check(err)
	if string(got) != logPath {
		t.Fatalf("pager opened %q instead of %q", got, logPath)
	}
}
