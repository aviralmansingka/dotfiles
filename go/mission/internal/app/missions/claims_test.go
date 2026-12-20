package missions

import (
	"path/filepath"
	"sync"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestConcurrentClaimHasOneWinner(t *testing.T) {
	s, h := fixture(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	errors := []error{}
	for range 12 {
		wg.Go(func() {
			_, e := s.Claim(h, "", RunSpec{Actor: "scout"})
			mu.Lock()
			defer mu.Unlock()
			if e == nil {
				wins++
			} else {
				errors = append(errors, e)
			}
		})
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d winners", wins)
	}
	for _, e := range errors {
		wantCode(t, e, "claim_unknown")
	}
	r, e := s.Load(h)
	must(t, e)
	if len(r.State.Attempts) != 1 {
		t.Fatal("duplicate attempt committed")
	}
}

func TestPiAttachmentIsIdempotentAndRejectsOtherOwners(t *testing.T) {
	s, h, p := piFixture(t)
	c, e := s.Attach(h, p)
	must(t, e)
	replayed, e := s.Attach(h, p)
	must(t, e)
	if replayed.Attempt.ID != c.Attempt.ID {
		t.Fatal("attach created duplicate attempt")
	}
	wrong := p
	wrong.SessionID = "other"
	piHeader(t, wrong)
	_, e = s.Attach(h, wrong)
	wantCode(t, e, "claim_unknown")
	piHeader(t, p)
	r, e := s.Load(h)
	must(t, e)
	m := r.Mission
	m.Slug = "another-mission"
	other, e := s.Create(m)
	must(t, e)
	_, e = s.Workspace(other.Handle, p.Cwd, "", "")
	wantCode(t, e, "worktree_busy")
	_, e = s.Claim(other.Handle, "", RunSpec{Actor: "scout", SessionID: "untracked", Cwd: p.Cwd})
	wantCode(t, e, "worktree_busy")
	if len(r.State.Attempts) != 1 || r.State.Runtime.SessionID != p.SessionID {
		t.Fatal("owner changed")
	}
}

func TestLegacyLaunchFieldsRemainHistoryWithoutGatingAttach(t *testing.T) {
	s, h, p := piFixture(t)
	_, e := s.Update(h, func(r *mission.Record) error {
		r.State.Runtime.LaunchID, r.State.Runtime.LaunchAck = "launch-old", "ack-old"
		return nil
	})
	must(t, e)
	_, e = s.Attach(h, p)
	must(t, e)
	r, e := s.Load(h)
	must(t, e)
	b := r.State.Runtime
	if b.LaunchID != "launch-old" || b.LaunchAck != "ack-old" || b.SessionID != p.SessionID {
		t.Fatalf("lost history or session ownership: %+v", b)
	}
}

func TestWorkspaceReuseAndSessionHeaderValidation(t *testing.T) {
	s, h, p := piFixture(t)
	r, e := s.Workspace(h, "", "main", t.TempDir())
	must(t, e)
	if r.State.Runtime.Cwd != p.Cwd {
		t.Fatal("workspace replaced")
	}
	bad := p
	bad.Cwd = filepath.Dir(p.Cwd)
	_, e = s.Attach(h, bad)
	wantCode(t, e, "session_cwd_mismatch")
	bad = p
	bad.SessionID = "mismatch"
	_, e = s.Attach(h, bad)
	wantCode(t, e, "invalid_session")
}

func TestMissionsKeepPerWorktreeWorkspaces(t *testing.T) {
	s, h, p := piFixture(t)
	_, e := s.Attach(h, p)
	must(t, e)
	r, e := s.Load(h)
	must(t, e)
	m := r.Mission
	m.Slug = "second-mission"
	second, e := s.Create(m)
	must(t, e)
	second, e = s.Workspace(second.Handle, "", "main", t.TempDir())
	must(t, e)
	other := p
	other.Cwd = second.State.Runtime.Cwd
	other.SessionID = "second-session"
	other.SessionFile = filepath.Join(t.TempDir(), "pi.jsonl")
	other.Workspace = "mission-workspace"
	other.Pane = "mission-workspace:p1"
	piHeader(t, other)
	c, e := s.Attach(second.Handle, other)
	must(t, e)
	if c.Attempt.Cwd == p.Cwd {
		t.Fatal("missions share a worktree")
	}
	r, e = s.Load(h)
	must(t, e)
	second, e = s.Load(second.Handle)
	must(t, e)
	if r.State.Runtime.Workspace == second.State.Runtime.Workspace {
		t.Fatal("missions share a worktree workspace")
	}
	m.Slug = "legacy-mission"
	legacy, e := s.Create(m)
	must(t, e)
	legacy, e = s.Workspace(legacy.Handle, "", "main", t.TempDir())
	must(t, e)
	old := p
	old.Cwd = legacy.State.Runtime.Cwd
	old.SessionID = "legacy-session"
	old.SessionFile = filepath.Join(t.TempDir(), "legacy.jsonl")
	piHeader(t, old)
	if _, e = s.Attach(legacy.Handle, old); e != nil {
		t.Fatalf("legacy primary-workspace mission refused: %v", e)
	}
}
