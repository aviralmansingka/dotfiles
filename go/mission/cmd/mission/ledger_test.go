package main

import (
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/adapters/checks"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func ledgerFixture(t *testing.T) (*App, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.addRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	m := mission.Mission{Repo: "dotfiles", Slug: "ledger-mission", Title: "Ledger mission", Goal: "Keep every attempt", Kind: "research",
		Steps: []mission.Step{{Title: "First", Output: "first.md"}, {Title: "Second", Output: "second.md"}, {Title: "Third", Output: "third.md"}}}
	r, e := s.create(m)
	must(t, e)
	return s, r.Handle
}

func ledger(t *testing.T, s *App, h string) mission.Record {
	t.Helper()
	r, e := s.load(h)
	must(t, e)
	return r
}

func clobber(t *testing.T, s *App, r mission.Record) {
	t.Helper()
	d, e := s.dir(r.Handle)
	must(t, e)
	b, e := platform.Markdown(r.State, vaultfs.StateBody(r))
	must(t, e)
	must(t, platform.AtomicWrite(filepath.Join(d, "state.md"), b))
}

func TestStaleSaveCannotDropClaimedAttempt(t *testing.T) {
	s, h := ledgerFixture(t)
	stale := ledger(t, s, h)
	claimTest(t, s, h)
	if got := len(ledger(t, s, h).State.Attempts); got != 1 {
		t.Fatalf("claim saved %d attempts", got)
	}
	stale.State.Revision++
	e := s.save(&stale)
	wantCode(t, e, "revision_conflict")
	if got := len(ledger(t, s, h).State.Attempts); got != 1 {
		t.Fatalf("stale save left %d attempts; the claim was lost", got)
	}
}

func TestDivergentLockCannotDropClaimedAttempt(t *testing.T) {
	s, h := ledgerFixture(t)
	otherStore, e := vaultfs.Open(s.Repo.VaultPath(), vaultfs.WithLockDir(t.TempDir()))
	must(t, e)
	other := newApp(otherStore, checks.New(), hostCatalog{}, gitworktree.Workspace{}, "mission")
	loaded, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, e := other.mutate(h, func(r *mission.Record) error {
			close(loaded)
			<-release
			return nil
		})
		done <- e
	}()
	<-loaded
	c := claimTest(t, s, h)
	close(release)
	e = <-done
	wantCode(t, e, "revision_conflict")
	r := ledger(t, s, h)
	if len(r.State.Attempts) != 1 || r.State.Active != c.Attempt.ID {
		t.Fatalf("attempt %s was lost: attempts=%d active=%s", c.Attempt.ID, len(r.State.Attempts), r.State.Active)
	}
}

func TestSharedLockSeesTheClaimedAttempt(t *testing.T) {
	s, h := ledgerFixture(t)
	c := claimTest(t, s, h)
	var seen mission.Record
	_, e := s.mutate(h, func(r *mission.Record) error { seen = *r; return nil })
	must(t, e)
	if len(seen.State.Attempts) != 1 || seen.State.Active != c.Attempt.ID {
		t.Fatalf("second actor saw %d attempts, active %s", len(seen.State.Attempts), seen.State.Active)
	}
}

func TestRepairAdmitsOrphanedAttempt(t *testing.T) {
	s, h := ledgerFixture(t)
	first := claimTest(t, s, h)
	stale := ledger(t, s, h)
	result(t, s, first, "First result")
	_, e := s.finish(h, first.Attempt.ID, false, "Done")
	must(t, e)
	second := claimTest(t, s, h)
	clobber(t, s, stale)
	if got := len(ledger(t, s, h).State.Attempts); got != 1 {
		t.Fatalf("clobber left %d attempts", got)
	}
	r, e := s.repair(h)
	must(t, e)
	if len(r.State.Attempts) != 2 {
		t.Fatalf("repair re-admitted %d attempts, want 2", len(r.State.Attempts))
	}
	restored, e := mission.FindAttempt(&r.State, second.Attempt.ID)
	must(t, e)
	if !mission.Active(*restored) || restored.Step != "S02" {
		t.Fatalf("restored attempt is %s on %s", restored.Status, restored.Step)
	}
	if r.State.Active != second.Attempt.ID || r.State.Current != "S02" || r.State.Steps["S02"].Status != "running" || r.State.Status != "running" {
		t.Fatalf("repair did not restore ownership: active=%s current=%s step=%s status=%s",
			r.State.Active, r.State.Current, r.State.Steps["S02"].Status, r.State.Status)
	}
	if a, _ := mission.FindAttempt(&r.State, first.Attempt.ID); a.Status != "interrupted" || r.State.Steps["S01"].Status != "failed" {
		t.Fatalf("older open attempt kept %s and step %s", a.Status, r.State.Steps["S01"].Status)
	}
	if got := len(r.State.Attempts); got != 2 || r.State.Attempts[1].ID != second.Attempt.ID {
		t.Fatal("re-admitted attempts are not in sequence order")
	}
	again, e := s.repair(h)
	must(t, e)
	if len(again.State.Attempts) != 2 {
		t.Fatalf("second repair re-admitted again: %d attempts", len(again.State.Attempts))
	}
}

func TestRepairKeepsParallelClaims(t *testing.T) {
	f := writers(t)
	s, err := openApp(t, f.vault)
	must(t, err)
	left := f.writer("claim", "S02")().ok(t)
	stale := ledger(t, s, f.handle)
	right := f.writer("claim", "S03")().ok(t)
	clobber(t, s, stale)
	r, err := s.repair(f.handle)
	must(t, err)
	for _, id := range []string{left.ID, right.ID} {
		_, err := runFor(&r, id)
		must(t, err)
	}
}

func TestRepairKeepsAPassedStep(t *testing.T) {
	s, h := ledgerFixture(t)
	stale := ledger(t, s, h)
	first := claimTest(t, s, h)
	result(t, s, first, "First result")
	if _, e := s.finish(h, first.Attempt.ID, false, "Done"); e != nil {
		t.Fatal(e)
	}
	second := claimTest(t, s, h)
	clobber(t, s, stale)
	r, e := s.repair(h)
	must(t, e)
	if len(r.State.Attempts) != 2 || r.State.Active != second.Attempt.ID {
		t.Fatalf("repair left %d attempts, active %s", len(r.State.Attempts), r.State.Active)
	}
	if r.State.Steps["S01"].Status != "merged" {
		t.Fatalf("repair demoted a merged step to %s", r.State.Steps["S01"].Status)
	}
}
