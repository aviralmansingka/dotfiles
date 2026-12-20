package ledger

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type projectionRecords struct {
	Records
	committed bool
}

func (v projectionRecords) Update(h, writer string, fn func(*mission.Record) error) (mission.Record, error) {
	if v.committed {
		r, e := v.Records.Update(h, writer, fn)
		if e != nil {
			return r, e
		}
		return r, mission.Problem("projection_failed", "state committed; projection failed")
	}
	return v.Records.Update(h, writer, func(r *mission.Record) error {
		if e := fn(r); e != nil {
			return e
		}
		return mission.Problem("revision_conflict", "save refused")
	})
}

func projectionFixture(t *testing.T) (*testApp, string, bus.Store) {
	t.Helper()
	t.Setenv("USER", "projection-test")
	s, h := fixture(t)
	b, e := openSQLite(context.Background(), filepath.Join(t.TempDir(), "bus.db"))
	must(t, e)
	t.Cleanup(func() { b.Close() })
	s.Bus = func() (bus.Store, error) { return b, nil }
	s.wire()
	return s, h, b
}

func projectionMessages(t *testing.T, b bus.Store, h string) []bus.Message {
	t.Helper()
	result, e := b.Read(context.Background(), bus.ReadFilter{Channel: "m/" + h, Limit: 1000})
	must(t, e)
	return result
}

func TestLedgerProjectionCommitBoundary(t *testing.T) {
	for _, mode := range []string{"callback", "no-write", "save", "projection"} {
		t.Run(mode, func(t *testing.T) {
			s, h, b := projectionFixture(t)
			if mode == "save" || mode == "projection" {
				s.Records = projectionRecords{Records: s.Records, committed: mode == "projection"}
				s.wire()
			}
			_, e := s.Update(h, func(r *mission.Record) error {
				r.State.Status, r.State.Sortie = mission.StatusRunning, 1
				switch mode {
				case "callback":
					return errors.New("callback refused")
				case "no-write":
					return mission.ErrNoWrite
				}
				return nil
			})
			posts := projectionMessages(t, b, h)
			if mode == "projection" {
				wantCode(t, e, "projection_failed")
				if len(posts) != 1 || posts[0].Labels["mission.event"] != "started" || load(t, s, h).State.Status != mission.StatusRunning {
					t.Fatalf("committed state was not projected: %+v", posts)
				}
			} else if len(posts) != 0 || load(t, s, h).State.Status != mission.StatusReady {
				t.Fatalf("uncommitted state was projected: %v %+v", e, posts)
			}
		})
	}
}

func TestLedgerProjectionCheckpointWithoutClaim(t *testing.T) {
	s, h, b := projectionFixture(t)
	r, e := s.Update(h, func(r *mission.Record) error {
		r.State.Status, r.State.Pending = mission.StatusWaiting, "C01"
		r.State.Checkpoints["C01"] = mission.CheckState{Status: "pending"}
		return nil
	})
	must(t, e)
	posts := projectionMessages(t, b, h)
	if len(posts) != 2 || posts[0].Re != 0 || posts[0].Author != "projection-test/captain-test-mission" || posts[1].Re != posts[0].ID || posts[1].Labels["mission.event"] != "checkpoint-reached" {
		t.Fatalf("checkpoint arrival did not establish its thread: %+v", posts)
	}
	stored := load(t, s, h)
	if stored.State.Steps["S01"].ThreadID != posts[0].ID || r.State.Revision != stored.State.Revision {
		t.Fatalf("thread metadata or returned revision is stale: returned %+v stored %+v", r.State, stored.State)
	}
	_, e = s.Update(h, func(r *mission.Record) error {
		r.State.Steps["S01"] = mission.StepState{Status: "passed"}
		r.State.Checkpoints["C01"] = mission.CheckState{Status: "accepted"}
		r.State.Decisions = append(r.State.Decisions, mission.Decision{Checkpoint: "C01", Decision: "accept", Actor: "general", Note: "accepted"})
		return nil
	})
	must(t, e)
	posts = projectionMessages(t, b, h)
	if len(posts) != 3 || posts[2].Re != posts[0].ID || load(t, s, h).State.Steps["S01"].ThreadID != posts[0].ID {
		t.Fatalf("decision or replacement state lost its thread: %+v", posts)
	}
}

func TestLedgerProjectionMissionRoots(t *testing.T) {
	for _, tc := range []struct {
		from, to mission.MissionStatus
		event    string
	}{
		{mission.StatusReady, mission.StatusRunning, "started"},
		{mission.StatusRunning, mission.StatusStopped, "stopped"},
		{mission.StatusStopped, mission.StatusWaiting, "resumed"},
		{mission.StatusRunning, mission.StatusRetrying, "retried"},
		{mission.StatusFailed, mission.StatusRunning, "retried"},
		{mission.StatusCanceled, mission.StatusRunning, "retried"},
		{mission.StatusWaiting, mission.StatusSucceeded, "succeeded"},
		{mission.StatusRunning, mission.StatusFailed, "failed"},
		{mission.StatusRunning, mission.StatusCanceled, "canceled"},
	} {
		t.Run(string(tc.from+"/"+tc.to), func(t *testing.T) {
			s, h, b := projectionFixture(t)
			_, e := s.Records.Update(h, "fixture", func(r *mission.Record) error {
				r.State.Status = tc.from
				return nil
			})
			must(t, e)
			_, e = s.Update(h, func(r *mission.Record) error {
				r.State.Status, r.State.Sortie = tc.to, 1
				return nil
			})
			must(t, e)
			posts := projectionMessages(t, b, h)
			if len(posts) != 1 || posts[0].Re != 0 || posts[0].Labels["mission.event"] != tc.event || posts[0].Labels["kind"] != "event" {
				t.Fatalf("missing mission root: %+v", posts)
			}
			if step, ok := posts[0].Labels["step"]; !ok || step != "" {
				t.Fatalf("mission root must carry an empty step: %+v", posts[0])
			}
		})
	}
}

func TestLedgerProjectionAfterAttemptPathFailure(t *testing.T) {
	s, h, b := projectionFixture(t)
	d, e := s.Files.Dir(h)
	must(t, e)
	attempts := filepath.Join(d, "attempts")
	must(t, os.RemoveAll(attempts))
	must(t, os.Symlink(t.TempDir(), attempts))
	_, e = s.Update(h, func(r *mission.Record) error {
		r.State.Attempts = append(r.State.Attempts, mission.Attempt{ID: "run-1", Sequence: 1, Step: "S01", Status: "running", Events: []mission.Event{{ID: "note-1", Type: "note", Summary: "committed"}}})
		return nil
	})
	wantCode(t, e, "projection_failed")
	posts := projectionMessages(t, b, h)
	if len(posts) != 3 || posts[1].Labels["mission.event"] != "claimed" || posts[2].Labels["mission.event"] != "note" || posts[2].Re != posts[0].ID {
		t.Fatalf("post-commit path failure lost committed events: %+v", posts)
	}
	if load(t, s, h).State.Steps["S01"].ThreadID != posts[0].ID {
		t.Fatal("thread ID was not committed after the projection failed")
	}
}
