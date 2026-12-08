package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func TestNeverRunBriefIsRebaselined(t *testing.T) {
	s, h, _ := recordFixture(t)
	d, _ := s.dir(h)
	f := filepath.Join(d, "mission.md")
	b, e := os.ReadFile(f)
	must(t, e)
	must(t, os.WriteFile(f, append(b, []byte("\nEdited after mission new")...), 0600))
	args, e := platform.ParseArgs([]string{"step", "edit", h, "S01", "--acceptance", "Recorded"})
	must(t, e)
	_, e = cmdStep(args, s)
	must(t, e)
	must(t, os.WriteFile(f, append(b, []byte("\nEdited twice")...), 0600))
	out, e := s.complete(h, "S01", completeReq{Evidence: []string{"abc1234"}, Note: "Done", Actor: "owner"})
	must(t, e)
	if out.Status != "succeeded" {
		t.Fatalf("complete after a brief edit: %+v", out)
	}
	j, e := os.ReadFile(filepath.Join(d, "journal.jsonl"))
	must(t, e)
	if !strings.Contains(string(j), "brief re-baselined") {
		t.Fatalf("journal misses the re-baseline: %s", j)
	}
}

func TestCompleteRunsChecksInCwd(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "work done")
	_, e := s.mutate(h, func(r *mission.Record) error {
		st := *r.State.Attempts[0].Definition
		st.Checks = []string{"cmd:test -f marker"}
		r.State.Attempts[0].Definition = &st
		r.State.Attempts[0].Cwd = "/gone/checkout"
		return nil
	})
	must(t, e)
	_, e = s.complete(h, "S01", completeReq{})
	wantCode(t, e, "missing_checkout")
	if !strings.Contains(e.Error(), "/gone/checkout") || !strings.Contains(e.Error(), "--cwd") {
		t.Fatalf("missing checkout must name the directory and --cwd: %v", e)
	}
	_, e = s.complete(h, "S01", completeReq{Cwd: "/also/gone"})
	wantCode(t, e, "missing_checkout")
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "marker"), []byte("ok"), 0600))
	out, e := s.complete(h, "S01", completeReq{Cwd: dir})
	must(t, e)
	if out.Status != "succeeded" || out.Attempt != c.Attempt.ID {
		t.Fatalf("complete in --cwd: %+v", out)
	}
}

func TestDeprecatedOwnerFlagAndTokenAreIgnored(t *testing.T) {
	s, h := fixture(t)
	t.Setenv("MISSION_TOKEN", "anything")
	c := claimTest(t, s, h)
	result(t, s, c, "work done")
	for _, argv := range [][]string{{"finish", h, "--owner", "--token", "x"}} {
		a, e := platform.ParseArgs(argv)
		must(t, e)
		_, e = dispatch(argv[0], a, s)
		must(t, e)
	}
	r, e := s.load(h)
	must(t, e)
	if r.State.Steps["S01"].Status != "passed" {
		t.Fatalf("finish --owner must complete the held step: %+v", r.State.Steps)
	}
}
