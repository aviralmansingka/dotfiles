package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func reportedAttempt(t *testing.T) (*App, string, mission.Claim) {
	t.Helper()
	s, h := fixture(t)
	c, e := s.claim(h, "scout", "session-gone", "", true)
	must(t, e)
	result(t, s, c, "work the session reported")
	r, e := s.finish(h, c.Attempt.ID, c.Token, false, "done", false, 0)
	must(t, e)
	if a, _ := mission.FindAttempt(&r.State, c.Attempt.ID); a.Status != "reported" {
		t.Fatalf("fixture attempt is %s, want reported", a.Status)
	}
	_, e = s.mutate(h, func(r *mission.Record) error {
		r.State.Attempts[0].Machine = "another-host"
		r.State.Attempts[0].SessionFile = "/gone/session.jsonl"
		return nil
	})
	must(t, e)
	return s, h, c
}

func TestOwnerFinishClosesReportedAttempt(t *testing.T) {
	s, h, c := reportedAttempt(t)
	r, e := s.ownerClose(h, "", false, "", "owner", "")
	must(t, e)
	a, e := mission.FindAttempt(&r.State, c.Attempt.ID)
	must(t, e)
	if a.Status != "succeeded" || len(a.Verifications) != 1 || r.State.Steps["S01"].Status != "passed" || r.State.Pending != "C01" {
		t.Fatalf("owner finish: %+v state %+v", a, r.State)
	}
	if last := a.Events[len(a.Events)-1]; last.Summary != "closed by owner owner" {
		t.Fatalf("owner close not recorded: %+v", last)
	}
}

func TestOwnerFinishRefusesFailingChecks(t *testing.T) {
	s, h, c := reportedAttempt(t)
	_, e := s.mutate(h, func(r *mission.Record) error {
		st := *r.State.Attempts[0].Definition
		st.Checks = []string{"cmd:false"}
		r.State.Attempts[0].Definition = &st
		return nil
	})
	must(t, e)
	_, e = s.ownerClose(h, c.Attempt.ID, false, "", "owner", "")
	wantCode(t, e, "checks_failed")
}

func TestOwnerFailNeedsNote(t *testing.T) {
	s, h, c := reportedAttempt(t)
	_, e := s.ownerClose(h, "", true, " ", "owner", "")
	wantCode(t, e, "usage")
	r, e := s.ownerClose(h, "", true, "session lost", "owner", "")
	must(t, e)
	a, _ := mission.FindAttempt(&r.State, c.Attempt.ID)
	if a.Status != "failed" || r.State.Steps["S01"].Status != "failed" || r.State.Active != "" {
		t.Fatalf("owner fail: %+v", a)
	}
	if last := a.Events[len(a.Events)-1]; last.Summary != "closed by owner owner: session lost" {
		t.Fatalf("owner fail not recorded: %+v", last)
	}
}

func TestOwnerAbandonReleasesForeignHost(t *testing.T) {
	s, h := ledgerFixture(t)
	c := claimTest(t, s, h)
	_, e := s.mutate(h, func(r *mission.Record) error {
		r.State.Attempts[0].PID = 1
		r.State.Attempts[0].Machine = "another-host"
		return nil
	})
	must(t, e)
	_, e = s.abandon(h, c.Attempt.ID, "owner gone", false)
	wantCode(t, e, "busy")
	if !strings.Contains(e.Error(), "mission abandon "+h+" --attempt "+c.Attempt.ID+" --owner") {
		t.Fatalf("refusal must name the owner release: %v", e)
	}
	v, e := s.abandon(h, c.Attempt.ID, "owner gone", true)
	must(t, e)
	if v.Status != abandonedStatus || ledger(t, s, h).State.Active != "" {
		t.Fatalf("owner abandon: %+v", v)
	}
}

func TestOwnerAbandonStillRefusesLiveLocalProcess(t *testing.T) {
	s, h := ledgerFixture(t)
	c := claimTest(t, s, h)
	pid, _ := liveChild(t)
	recordPID(t, s, h, c.Attempt.ID, pid)
	_, e := s.abandon(h, c.Attempt.ID, "owner tab closed", true)
	wantCode(t, e, "busy")
}

func TestOwnershipErrorsNameTheOwnerCommand(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "work")
	fix := "mission finish " + h + " --attempt " + c.Attempt.ID + " --owner"
	_, e := s.finish(h, c.Attempt.ID, "wrong-token", false, "", false, 0)
	wantCode(t, e, "not_owner")
	if !strings.Contains(e.Error(), fix) {
		t.Fatalf("not_owner must name %q: %v", fix, e)
	}
	_, e = s.mutate(h, func(r *mission.Record) error {
		r.State.Attempts[0].Machine = "another-host"
		return nil
	})
	must(t, e)
	_, e = s.finish(h, c.Attempt.ID, c.Token, false, "", false, 0)
	wantCode(t, e, "foreign_host")
	if !strings.Contains(e.Error(), fix) {
		t.Fatalf("foreign_host must name %q: %v", fix, e)
	}
	_, e = s.mutate(h, func(r *mission.Record) error {
		r.State.Attempts[0].Machine = c.Attempt.Machine
		r.State.Active = ""
		return nil
	})
	must(t, e)
	_, e = s.verify(h, c.Attempt.ID, c.Token)
	wantCode(t, e, "stale_attempt")
	if !strings.Contains(e.Error(), "mission abandon "+h+" --attempt "+c.Attempt.ID+" --owner") {
		t.Fatalf("stale_attempt must name the owner release: %v", e)
	}
}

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
	out, e := s.record(h, "S01", []string{"abc1234"}, "Done", "", "owner")
	must(t, e)
	if out.Status != "succeeded" {
		t.Fatalf("record after a brief edit: %+v", out)
	}
	j, e := os.ReadFile(filepath.Join(d, "journal.jsonl"))
	must(t, e)
	if !strings.Contains(string(j), "brief re-baselined") {
		t.Fatalf("journal misses the re-baseline: %s", j)
	}
}

func TestOwnerCloseRunsChecksInCwd(t *testing.T) {
	s, h, c := reportedAttempt(t)
	_, e := s.mutate(h, func(r *mission.Record) error {
		st := *r.State.Attempts[0].Definition
		st.Checks = []string{"cmd:test -f marker"}
		r.State.Attempts[0].Definition = &st
		r.State.Attempts[0].Cwd = "/gone/checkout"
		return nil
	})
	must(t, e)
	_, e = s.ownerClose(h, "", false, "", "owner", "")
	wantCode(t, e, "missing_checkout")
	if !strings.Contains(e.Error(), "/gone/checkout") || !strings.Contains(e.Error(), "--cwd") {
		t.Fatalf("missing checkout must name the directory and --cwd: %v", e)
	}
	_, e = s.ownerClose(h, "", false, "", "owner", "/also/gone")
	wantCode(t, e, "missing_checkout")
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "marker"), []byte("ok"), 0600))
	r, e := s.ownerClose(h, "", false, "", "owner", dir)
	must(t, e)
	if a, _ := mission.FindAttempt(&r.State, c.Attempt.ID); a.Status != "succeeded" {
		t.Fatalf("owner close in --cwd: %+v", a)
	}
}

func TestOwnerCommandsRefusedInsideAnAttempt(t *testing.T) {
	s, h := fixture(t)
	for _, env := range []string{"MISSION_TOKEN", "MISSION_ATTEMPT"} {
		t.Run(env, func(t *testing.T) {
			t.Setenv(env, "set")
			for _, argv := range [][]string{{"record", h, "S01", "--evidence", "abc", "--note", "n"}, {"finish", h, "--owner"}, {"fail", h, "--owner", "--note", "n"}, {"abandon", h, "--attempt", "x", "--note", "n", "--owner"}} {
				a, e := platform.ParseArgs(argv)
				must(t, e)
				_, e = dispatch(argv[0], a, s)
				wantCode(t, e, "owner_only")
				if e.Error() != "owner commands are for the human, not a running attempt" {
					t.Fatalf("%v: %v", argv, e)
				}
			}
		})
	}
}
