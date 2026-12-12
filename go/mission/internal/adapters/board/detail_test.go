package board

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func TestGetStepThreadEvidenceAndCheckpoint(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	v, err := vaultfs.Open(t.TempDir(), vaultfs.WithLockDir(t.TempDir()))
	check(err)
	_, err = v.AddRepo("repo", t.TempDir(), "")
	check(err)
	r, err := v.Create(mission.Mission{Repo: "repo", Slug: "audit", Steps: []mission.Step{{ID: "S01", Title: "Audit"}},
		Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Ship?"}}})
	check(err)
	b, err := sqlitebus.Open(ctx, filepath.Join(t.TempDir(), "bus.db"))
	check(err)
	defer b.Close()
	post := func(re int64, actor, text string, labels map[string]string) int64 {
		labels["step"] = "S01"
		out, err := b.Post(ctx, bus.PostInput{Channel: "m/" + r.Handle, Author: "me/" + actor, Re: re, Text: text, Labels: labels, Reserved: true})
		check(err)
		return out.Message.ID
	}
	root := post(0, "captain-audit", "repo/audit S01 Audit", map[string]string{"kind": "thread"})
	post(root, "captain-audit", "evidence: Results\nevidence: report.pdf", map[string]string{"kind": "event", "mission.event": "evidence"})
	post(root, "trooper-audit-1", "Two logs", map[string]string{"kind": "progress", "run": "run-1", "evidence.1.path": "/first", "evidence.2.path": "/second", "evidence.1.sha256": "hash"})
	post(root, "captain-audit", "checkpoint-reached: C01: Ship?", map[string]string{"kind": "event", "mission.event": "checkpoint-reached"})
	post(root, "commander", "Earlier", map[string]string{"kind": "summary"})
	post(root, "commander-repo", "Ready to ship", map[string]string{"kind": "summary", "checkpoint": "C01"})
	post(root, "commander", "Other review", map[string]string{"kind": "summary", "checkpoint": "C02"})
	post(root, "trooper-audit-1", "Not the commander", map[string]string{"kind": "summary"})
	_, err = v.Update(r.Handle, "seed", func(r *mission.Record) error {
		r.State.Steps["S01"] = mission.StepState{ThreadID: root}
		r.State.Decisions = []mission.Decision{{Checkpoint: "C01", Decision: "accept", Actor: "general", Note: "Approved"}}
		return nil
	})
	check(err)
	src := Source{Tracker: v, Vault: v, Bus: b, Now: time.Now}
	row, _, err := src.Get(ctx, r.Handle+"/S01")
	check(err)
	d := row.Detail
	if d == nil || !slices.Equal(d.Evidence, []string{"evidence: Results\nevidence: report.pdf", "Two logs", "/first", "/second"}) {
		t.Fatalf("thread evidence: %+v", d)
	}
	if len(d.Checkpoints) != 1 || d.Checkpoints[0].Summary != "Ready to ship" || !strings.Contains(d.Checkpoints[0].Decision, "Approved") {
		t.Fatalf("checkpoint: %+v", d.Checkpoints)
	}
}

func TestRunDetailKeepsVerdictsButRejectsUnsafePaths(t *testing.T) {
	v, err := vaultfs.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, err := v.Dir("repo/audit")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(dir, "..", "outside.log")
	if err := os.WriteFile(outside, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.log")); err != nil {
		t.Fatal(err)
	}
	src := Source{Vault: v}
	run := src.runDetail("repo/audit", mission.Attempt{Briefing: true, Artifact: "../outside.log", Verifications: []mission.Verification{
		{Results: []mission.CheckResult{{Verdict: "failed", Evidence: []mission.Evidence{{Path: "link.log"}}}}},
		{Results: []mission.CheckResult{{Verdict: "passed", Evidence: []mission.Evidence{{Path: "../outside.log"}}}}},
	}})
	if run.Role != "" || run.Briefing != "" || len(run.Checks) != 2 || run.Checks[0].Verdict != "failed" || run.Checks[1].Verdict != "passed" || run.Checks[0].Log != "" || run.Checks[1].Log != "" {
		t.Fatalf("run: %+v", run)
	}
}
