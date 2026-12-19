package missions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func claimState(t *testing.T, s *App, h, run string) string {
	t.Helper()
	r, e := s.Load(h)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, run)
	must(t, e)
	v, e := s.claimOf(*a)
	must(t, e)
	return v.State
}

func beatAt(t *testing.T, s *App, run string, ago time.Duration) {
	t.Helper()
	must(t, s.Beats.Beat(run, time.Now().Add(-ago)))
}

func TestClaimIsLiveWhileItBeatsAndStaleOnceItStops(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	if got := claimState(t, s, h, c.Attempt.ID); got != ClaimUnknown {
		t.Fatalf("a claim that never beat is %s", got)
	}
	must(t, s.Beat(h, c.Attempt.ID))
	if got := claimState(t, s, h, c.Attempt.ID); got != ClaimLive {
		t.Fatalf("a beating claim is %s", got)
	}
	beatAt(t, s, c.Attempt.ID, 3*time.Minute)
	if got := claimState(t, s, h, c.Attempt.ID); got != claimStale {
		t.Fatalf("a claim whose beats stopped is %s", got)
	}
	r, e := s.Load(h)
	must(t, e)
	if r.State.Active != c.Attempt.ID || r.State.Steps["S01"].Status != "running" {
		t.Fatal("a stale claim must never be freed on a timer")
	}
}

func TestLiveClaimIsRefusedNamingTheHolder(t *testing.T) {
	s, h := fixture(t)
	c, e := s.Claim(h, "S01", RunSpec{Actor: "scout", Harness: "claude"})
	must(t, e)
	must(t, s.Beat(h, c.Attempt.ID))
	_, e = s.Claim(h, "S01", RunSpec{Actor: "other", Take: true})
	wantCode(t, e, "claim_held")
	for _, want := range []string{c.Attempt.ID, "scout via claude", platformMachine(s), "mission open " + h + " S01"} {
		if !strings.Contains(e.Error(), want) {
			t.Fatalf("refusal must name %q: %v", want, e)
		}
	}
}

func platformMachine(s *App) string { return s.Catalog.Machine() }

func TestStaleClaimIsTakenOverAndTheOldRunIsFenced(t *testing.T) {
	s, h := fixture(t)
	old := claimTest(t, s, h)
	beatAt(t, s, old.Attempt.ID, 5*time.Minute)
	next, e := s.Claim(h, "S01", RunSpec{Actor: "worker"})
	must(t, e)
	r, e := s.Load(h)
	must(t, e)
	a, _ := mission.FindAttempt(&r.State, old.Attempt.ID)
	if a.Status != takenOver || a.TakenOverBy != next.Attempt.ID || a.Ended == "" || a.HeartbeatAt == "" || r.State.Active != next.Attempt.ID {
		t.Fatalf("takeover not recorded on the old run: %+v", a)
	}
	if last := a.Events[len(a.Events)-1]; last.Type != "run-taken-over" || !strings.Contains(last.Summary, "stale") || !strings.Contains(last.Summary, "worker") {
		t.Fatalf("takeover event: %+v", last)
	}
	e = s.Beat(h, old.Attempt.ID)
	wantCode(t, e, "claim_lost")
	if !strings.Contains(e.Error(), next.Attempt.ID) {
		t.Fatalf("claim_lost must name the new holder: %v", e)
	}
	result(t, s, old, "late work")
	_, e = s.Complete(h, "S01", CompleteReq{Run: old.Attempt.ID})
	wantCode(t, e, "claim_lost")
	_, e = s.Progress(h, old.Attempt.ID, "", mission.Progress{ID: "p1", Status: "working", Summary: "still here"}, nil)
	wantCode(t, e, "claim_lost")
	_, e = s.Hook(h, old.Attempt.ID, mission.Event{Type: "note", Summary: "still here"})
	wantCode(t, e, "claim_lost")
}

func TestUnknownClaimNeedsTake(t *testing.T) {
	s, h := fixture(t)
	old := claimTest(t, s, h)
	_, e := s.Claim(h, "S01", RunSpec{Actor: "worker"})
	wantCode(t, e, "claim_unknown")
	if !strings.Contains(e.Error(), "--take") || !strings.Contains(e.Error(), old.Attempt.ID) {
		t.Fatalf("refusal must name the holder and --take: %v", e)
	}
	next, e := s.Claim(h, "S01", RunSpec{Actor: "worker", Take: true})
	must(t, e)
	r, e := s.Load(h)
	must(t, e)
	if a, _ := mission.FindAttempt(&r.State, old.Attempt.ID); a.TakenOverBy != next.Attempt.ID {
		t.Fatalf("takeover not recorded: %+v", a)
	}
}

func TestReleaseFreesTheStepAndFencesTheRun(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	r, e := s.Release(h, "S01", c.Attempt.ID, "")
	must(t, e)
	if r.State.Active != "" || r.State.Steps["S01"].Status != "pending" || r.State.Attempts[0].Status != ClaimReleased {
		t.Fatalf("release: %+v", r.State)
	}
	wantCode(t, s.Beat(h, c.Attempt.ID), "claim_lost")
	if _, e := s.Claim(h, "S01", RunSpec{Actor: "worker"}); e != nil {
		t.Fatalf("a released step is claimable without --take: %v", e)
	}
}

func TestCompleteRunsDeclaredChecksAndKeepsTheClaimOnFailure(t *testing.T) {
	s, h, checkout := recordFixture(t, "cmd:test -f built", "advisory:cmd:false")
	c, e := s.Claim(h, "S01", RunSpec{Actor: "worker", Cwd: worktreeFor(t, s, checkout)})
	must(t, e)
	result(t, s, c, "work")
	_, e = s.Complete(h, "S01", CompleteReq{Run: c.Attempt.ID})
	wantCode(t, e, "checks_failed")
	if !strings.Contains(e.Error(), "claim is kept") {
		t.Fatalf("refusal must say the claim is kept: %v", e)
	}
	r, e := s.Load(h)
	must(t, e)
	a, _ := mission.FindAttempt(&r.State, c.Attempt.ID)
	last := a.Events[len(a.Events)-1]
	if r.State.Active != c.Attempt.ID || a.Status != "running" || last.Type != "checks-completed" || !strings.Contains(last.Summary, "cmd:test -f built: failed") {
		t.Fatalf("a failed check must be logged on the run and keep its claim: %+v", a)
	}
	must(t, os.WriteFile(filepath.Join(c.Attempt.Cwd, "built"), []byte("ok"), 0600))
	_, e = s.Complete(h, "S01", CompleteReq{Run: c.Attempt.ID, Evidence: []string{"abc1234"}})
	wantCode(t, e, "uncommitted_changes")
	if !strings.Contains(e.Error(), "built") {
		t.Fatalf("the refusal names the uncommitted files: %v", e)
	}
	commitAll(t, c.Attempt.Cwd)
	out, e := s.Complete(h, "S01", CompleteReq{Run: c.Attempt.ID, Evidence: []string{"abc1234"}})
	must(t, e)
	if out.Status != "succeeded" || !strings.Contains(out.Checks, "advisory: advisory:cmd:false: failed") {
		t.Fatalf("an advisory failure must not block: %+v", out)
	}
	r, e = s.Load(h)
	must(t, e)
	v := r.State.Attempts[0].Verifications
	if len(v) != 2 || len(v[1].Results) != 3 {
		t.Fatalf("each complete saves a verdict per declared check: %+v", v)
	}
	for _, res := range v[1].Results {
		if len(res.Evidence) == 0 || !strings.HasPrefix(res.Evidence[0].Hash, "sha256:") {
			t.Fatalf("each verdict keeps its log and hash: %+v", res)
		}
	}
	if r.State.Active != "" || r.State.Steps["S01"].Status != "passed" || claimState(t, s, h, c.Attempt.ID) != ClaimReleased {
		t.Fatalf("a passing complete releases the claim: %+v", r.State)
	}
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	gitFixture(t, dir, "add", "-A")
	gitFixture(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "work")
}

func worktreeFor(t *testing.T, s *App, checkout string) string {
	t.Helper()
	gitFixture(t, checkout, "init", "-b", "main")
	gitFixture(t, checkout, "config", "user.name", "Test")
	gitFixture(t, checkout, "config", "user.email", "test@example.invalid")
	gitFixture(t, checkout, "config", "commit.gpgsign", "false")
	gitFixture(t, checkout, "commit", "--allow-empty", "-m", "fixture")
	wt := filepath.Join(t.TempDir(), "wt")
	gitFixture(t, checkout, "worktree", "add", "-b", "mission/outside-work", wt)
	return wt
}

func TestLedgerWrittenBeforeClaimsLoads(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	d, e := s.dir(h)
	must(t, e)
	p := filepath.Join(d, "state.md")
	b, e := os.ReadFile(p)
	must(t, e)
	line := "- id: " + c.Attempt.ID + "\n"
	i := strings.Index(string(b), line)
	if i < 0 {
		t.Fatal("attempt line not found")
	}
	indent := strings.Repeat(" ", i-strings.LastIndex(string(b[:i]), "\n")-1+2)
	old := strings.Replace(string(b), line, line+indent+"token_hash: sha256:0000\n"+indent+"managed: true\n"+indent+"settled: false\n"+indent+"reported_failure: false\n", 1)
	if old == string(b) {
		t.Fatal("fixture did not inject the old fields")
	}
	must(t, os.WriteFile(p, []byte(old), 0600))
	r, e := s.Load(h)
	must(t, e)
	if r.State.Active != c.Attempt.ID || r.State.Attempts[0].Status != "running" {
		t.Fatalf("old ledger: %+v", r.State)
	}
	if got := claimState(t, s, h, c.Attempt.ID); got != ClaimUnknown {
		t.Fatalf("an old claim with no heartbeat is %s", got)
	}
	result(t, s, c, "done before the upgrade")
	out, e := s.Complete(h, "S01", CompleteReq{})
	must(t, e)
	if out.Status != "succeeded" {
		t.Fatalf("an old claim completes: %+v", out)
	}
}
