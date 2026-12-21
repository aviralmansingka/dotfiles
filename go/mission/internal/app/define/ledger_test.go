package define

import (
	"strconv"
	"sync"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func ledgerFixture(t *testing.T) (*testApp, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.addRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	m := mission.Mission{Repo: "dotfiles", Slug: "ledger-mission", Title: "Ledger mission", Goal: "Keep every attempt", Kind: "research",
		Steps: []mission.Step{{Title: "First", Output: "first.md"}, {Title: "Second", Output: "second.md"}, {Title: "Third", Output: "third.md"}}}
	r, e := s.Create(m)
	must(t, e)
	return s, r.Handle
}

func TestConcurrentWriterCannotDropClaimedAttempt(t *testing.T) {
	s, h := ledgerFixture(t)
	otherStore, e := openStore(t, s.Files.VaultPath())
	must(t, e)
	other := newApp(otherStore, "mission")
	loaded, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var once sync.Once
	runs := 0
	go func() {
		_, e := other.mutate(h, func(r *mission.Record) error {
			runs++
			once.Do(func() { close(loaded); <-release })
			r.State.Question = "seen " + strconv.Itoa(len(r.State.Attempts))
			return nil
		})
		done <- e
	}()
	<-loaded
	c := claimTest(t, s, h)
	close(release)
	must(t, <-done)
	r := load(t, s, h)
	if runs != 2 || r.State.Question != "seen 1" || len(r.State.Attempts) != 1 || r.State.Active != c.Attempt.ID {
		t.Fatalf("attempt %s was lost or the writer did not retry: runs=%d question=%q attempts=%d active=%s", c.Attempt.ID, runs, r.State.Question, len(r.State.Attempts), r.State.Active)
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
