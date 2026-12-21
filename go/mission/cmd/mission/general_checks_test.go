package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/domain/mission"
)

func TestAcceptKeepsCheckedInputs(t *testing.T) {
	for _, change := range []string{"none", "input", "log", "definition", "unchecked", "different artifact"} {
		t.Run(change, func(t *testing.T) {
			s, h, c := fakeStepCheckout(t, "cmd:stub")
			checker := &fakeChecker{hash: "checked-input", verdicts: map[string]string{"cmd:stub": "passed"}, logs: map[string]string{"cmd:stub": "checked"}}
			s.Checks = checker
			before, e := s.verifier().Finish(h, c.Attempt.ID, false, "")
			must(t, e)
			code := "evidence_changed"
			switch change {
			case "input":
				checker.hash = "changed-input"
			case "log":
				v := before.State.Attempts[0].Verifications[0]
				p, e := s.Store.Path(before.Mission.Repo, before.Mission.Slug, v.Results[1].Evidence[0].Path)
				must(t, e)
				must(t, os.WriteFile(p, []byte("changed log"), 0600))
			case "definition":
				next := before.Mission
				next.Body += "\nChanged brief."
				before, e = s.definer().EditMission(h, next, before.State.Revision, false)
				must(t, e)
				code = "brief_changed"
			case "unchecked":
				before, e = s.ledger().Update(h, func(r *mission.Record) error { r.State.Attempts[0].Verifications = nil; return nil })
				must(t, e)
			case "different artifact":
				before, e = s.ledger().Update(h, func(r *mission.Record) error {
					cs := r.State.Checkpoints["C01"]
					cs.Evidence = "alternate.md"
					p, e := s.Store.Path(r.Mission.Repo, r.Mission.Slug, cs.Evidence)
					must(t, e)
					b := []byte("Never checked")
					must(t, os.WriteFile(p, b, 0600))
					cs.Hash = mission.Digest(b)
					r.State.Checkpoints["C01"] = cs
					return nil
				})
				must(t, e)
			}
			_, e = generalCLI(t, s, "accept", h, "--note", "Approved", "--as", "general")
			if change == "none" {
				must(t, e)
			} else {
				wantCode(t, e, code)
				after, e := s.ledger().Load(h)
				must(t, e)
				if after.State.Revision != before.State.Revision {
					t.Fatal("refusal changed the ledger")
				}
			}
			if len(checker.runs) != 1 {
				t.Fatalf("accept ran checks: %v", checker.runs)
			}
		})
	}
}

func TestAcceptCannotReviveFinishedMission(t *testing.T) {
	for _, status := range []mission.MissionStatus{mission.StatusCanceled, mission.StatusSucceeded} {
		t.Run(string(status), func(t *testing.T) {
			s, h, _, _ := pendingFixture(t)
			before, e := s.ledger().Update(h, func(r *mission.Record) error { r.State.Status = status; return nil })
			must(t, e)
			_, e = generalCLI(t, s, "accept", h, "C01", "--note", "Approved", "--as", "general")
			wantCode(t, e, "closed")
			after, e := s.ledger().Load(h)
			must(t, e)
			if after.State.Revision != before.State.Revision || after.State.Status != status {
				t.Fatalf("accept touched finished mission: %+v", after.State)
			}
		})
	}
}

func TestListKeepsRecentCancellationAfterOlderSortie(t *testing.T) {
	s, h := fixture(t)
	_, e := s.ledger().Update(h, func(r *mission.Record) error {
		r.State.Status = mission.StatusRetrying
		r.State.Sortie = 1
		r.State.Sorties = []mission.Sortie{{Number: 1, Outcome: mission.StatusFailed, Ended: time.Now().Add(-48 * time.Hour).Format(time.RFC3339)}}
		return nil
	})
	must(t, e)
	_, e = generalCLI(t, s, "cancel", h, "--note", "No more sorties", "--as", "general")
	must(t, e)
	records, e := s.views().Missions()
	must(t, e)
	if len(records) != 1 || records[0].State.Status != mission.StatusCanceled {
		t.Fatalf("recent cancellation missing: %v", records)
	}
}

func TestRemovedCreateNamesDefineEvenWithReset(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	env := runCLI(t, "--json", "create", "dotfiles/test-mission", "--reset", "--state-dir", t.TempDir())
	if env.OK || !strings.Contains(env.Error.Message, "mission define") {
		t.Fatalf("create --reset: %+v", env)
	}
}

func TestAcceptLastCheckpointSucceeds(t *testing.T) {
	s, h := fixture(t)
	r, e := s.ledger().Load(h)
	must(t, e)
	next := r.Mission
	next.Steps = next.Steps[:1]
	_, e = s.definer().EditMission(h, next, r.State.Revision, false)
	must(t, e)
	c := claimTest(t, s, h)
	result(t, s, c, "Evidence")
	_, e = s.verifier().Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	_, e = generalCLI(t, s, "accept", h, "C01", "--note", "Approved", "--as", "general")
	must(t, e)
	r, e = s.ledger().Load(h)
	must(t, e)
	if r.State.Status != "succeeded" || r.State.ClosedAt == "" || r.State.Pending != "" {
		t.Fatalf("last checkpoint: %+v", r.State)
	}
}

func TestDefineWarningsAndFrozenCheckpoint(t *testing.T) {
	s, h := fixture(t)
	r, e := s.ledger().Load(h)
	must(t, e)
	r.Mission.Steps[0].Agent = "pi"
	b, e := statefs.Markdown(r.Mission, r.Mission.Body)
	must(t, e)
	p := filepath.Join(t.TempDir(), "brief.md")
	must(t, os.WriteFile(p, b, 0600))
	out := captureStdout(t, func() {
		saved := os.Stderr
		os.Stderr = os.Stdout
		defer func() { os.Stderr = saved }()
		_, e = generalCLI(t, s, "define", h, "--file", p, "--as", "general")
	})
	must(t, e)
	for _, want := range []string{"agent", "output", "deprecated"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %s warning: %s", want, out)
		}
	}
	_, e = s.ledger().Update(h, func(r *mission.Record) error {
		r.State.Steps["S01"] = mission.StepState{Status: "passed"}
		r.State.Checkpoints["C01"] = mission.CheckState{Status: "accepted"}
		return nil
	})
	must(t, e)
	r, e = s.ledger().Load(h)
	must(t, e)
	r.Mission.Checkpoints[0].Question = "A different decision?"
	b, e = statefs.Markdown(r.Mission, r.Mission.Body)
	must(t, e)
	must(t, os.WriteFile(p, b, 0600))
	_, e = generalCLI(t, s, "define", h, "--file", p, "--as", "general")
	wantCode(t, e, "step_merged")
}

func TestCancelReleasesClaimAndStaysCanceled(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	_, e := generalCLI(t, s, "cancel", h, "--note", "cleanup", "--as", "general")
	must(t, e)
	r, e := s.ledger().Load(h)
	must(t, e)
	if r.State.Status != "canceled" || r.State.Active != "" || r.State.Attempts[0].Status != claims.ClaimReleased {
		t.Fatalf("cancel: %+v", r.State)
	}
	_, e = s.claims().Claim(h, "S01", claims.RunSpec{Actor: "trooper-test-1"})
	wantCode(t, e, "closed")
	_, e = s.verifier().Finish(h, c.Attempt.ID, false, "")
	if e == nil {
		t.Fatal("canceled run completed")
	}
	_, e = generalCLI(t, s, "cancel", h, "--note", "cleanup", "--as", "general")
	must(t, e)
	after, e := s.ledger().Load(h)
	must(t, e)
	if r.State.Revision != after.State.Revision {
		t.Fatal("repeat cancel wrote")
	}
}
