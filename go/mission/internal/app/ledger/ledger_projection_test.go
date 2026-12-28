package ledger

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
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
	ctx := context.Background()
	must(t, b.RegisterActor(ctx, "observer", ""))
	must(t, b.Follow(ctx, "observer", bus.FollowTarget{Channel: "m/" + h}))
	r, e := s.Update(h, func(r *mission.Record) error {
		r.State.Status, r.State.Pending = mission.StatusWaiting, "C01"
		r.State.Checkpoints["C01"] = mission.CheckState{Status: "pending"}
		return nil
	})
	must(t, e)
	posts := projectionMessages(t, b, h)
	if len(posts) != 3 || posts[0].Re != 0 || posts[0].Author != "projection-test/captain-test-mission" || posts[1].Re != posts[0].ID || posts[1].Labels["mission.event"] != "checkpoint-reached" {
		t.Fatalf("checkpoint arrival did not establish its thread: %+v", posts)
	}
	if len(posts[1].Mentions) != 0 || posts[1].Labels["mission.reason"] != "" {
		t.Fatalf("the step-thread event must not page the general a second time: %+v", posts[1])
	}
	notice := posts[2]
	if notice.Re != 0 || notice.Labels["mission.reason"] != bus.ReasonCheckpoint || notice.Labels["mission.checkpoint"] != "C01" || notice.Labels["mission.handle"] != h || len(notice.Mentions) != 1 || notice.Mentions[0] != "projection-test" {
		t.Fatalf("the checkpoint needs one top-level post that pages the general: %+v", notice)
	}
	want := "**C01 needs your review** · " + h + "\nProceed?\n\n**What to check**\n- **S01** Inspect: notes/hello.md holds the line \"hello from S01\".\n\n**Approve**\n`mission accept " + h + " C01 --note \"…\"`\n\n**Ask for changes** (S01 starts over with your note)\n`mission retry " + h + " S01 --note \"what to change\"`\n\nIn holotable: A approves, V asks for changes."
	if notice.Text != want {
		t.Fatalf("checkpoint notice:\n%s\nwant:\n%s", notice.Text, want)
	}
	stored := load(t, s, h)
	if stored.State.Steps["S01"].ThreadID != posts[0].ID || r.State.Revision != stored.State.Revision {
		t.Fatalf("thread metadata or returned revision is stale: returned %+v stored %+v", r.State, stored.State)
	}
	inbox := func(actor string, done bool) []bus.InboxEntry {
		entries, e := b.Inbox(ctx, bus.InboxQuery{Actor: actor, Done: done, Limit: 100})
		must(t, e)
		return entries
	}
	if got := inbox("projection-test", false); len(got) != 1 || got[0].Message.ID != notice.ID || got[0].Reason != bus.ReasonCheckpoint {
		t.Fatalf("the general's inbox must hold the notice once: %+v", got)
	}
	if got := inbox("observer", true); len(got) != 0 {
		t.Fatalf("nothing is done before the decision: %+v", got)
	}
	_, e = s.Update(h, func(r *mission.Record) error {
		r.State.Steps["S01"] = mission.StepState{Status: "passed"}
		r.State.Checkpoints["C01"] = mission.CheckState{Status: "accepted"}
		r.State.Decisions = append(r.State.Decisions, mission.Decision{Checkpoint: "C01", Decision: "accept", Actor: "general", Note: "looks right"})
		return nil
	})
	must(t, e)
	posts = projectionMessages(t, b, h)
	if len(posts) != 4 || posts[3].Re != posts[0].ID || load(t, s, h).State.Steps["S01"].ThreadID != posts[0].ID {
		t.Fatalf("decision or replacement state lost its thread: %+v", posts)
	}
	if posts[2].Text != "**C01 accepted by general: looks right**\nProceed?" || posts[2].EditedAt == nil {
		t.Fatalf("the notice must show its resolution: %q", posts[2].Text)
	}
	for _, actor := range []string{"projection-test", "observer"} {
		if got := inbox(actor, true); !slices.ContainsFunc(got, func(en bus.InboxEntry) bool { return en.Message.ID == notice.ID && en.ReadAt != nil }) {
			t.Fatalf("accepting must mark %s's checkpoint entry done: %+v", actor, got)
		}
	}
	if got := inbox("projection-test", false); len(got) != 0 {
		t.Fatalf("the general's inbox must be clear: %+v", got)
	}
}

func TestLedgerProjectionRetryResolvesCheckpoint(t *testing.T) {
	s, h, b := projectionFixture(t)
	_, e := s.Update(h, func(r *mission.Record) error {
		r.State.Status, r.State.Pending = mission.StatusWaiting, "C01"
		r.State.Checkpoints["C01"] = mission.CheckState{Status: "pending", Attempt: "run-1"}
		return nil
	})
	must(t, e)
	_, e = s.Update(h, func(r *mission.Record) error {
		r.State.Status, r.State.Pending = mission.StatusRunning, ""
		r.State.Checkpoints["C01"] = mission.CheckState{Status: mission.CheckpointNotReached}
		r.State.Attempts = append(r.State.Attempts, mission.Attempt{ID: "run-2", Sequence: 2, Step: "S01", Status: "running", RetryNote: "Add a trailing newline"})
		return nil
	})
	must(t, e)
	var notice bus.Message
	for _, m := range projectionMessages(t, b, h) {
		if m.Labels["mission.checkpoint"] == "C01" {
			notice = m
		}
	}
	if notice.Text != "**C01 sent back: S01 is retried: Add a trailing newline**\nProceed?" {
		t.Fatalf("a retry must resolve the notice: %q", notice.Text)
	}
	if got, e := b.Inbox(context.Background(), bus.InboxQuery{Actor: "projection-test", Limit: 100}); e != nil || len(got) != 0 {
		t.Fatalf("a retry must clear the checkpoint entry: %v %+v", e, got)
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

func TestLedgerProjectionStepThreadBelongsToItsTrooper(t *testing.T) {
	s, h, b := projectionFixture(t)
	ctx := context.Background()
	claim := func(id, agent string) {
		t.Helper()
		_, e := s.Update(h, func(r *mission.Record) error {
			r.State.Status, r.State.Sortie = mission.StatusRunning, 1
			r.State.Attempts = append(r.State.Attempts, mission.Attempt{ID: id, Sequence: len(r.State.Attempts) + 1, Step: "S01", Status: "running", Agent: agent})
			st := r.State.Steps["S01"]
			st.Status, st.Attempt = mission.StepRunning, id
			r.State.Steps["S01"] = st
			return nil
		})
		must(t, e)
	}
	hears := func(actor string) bool {
		t.Helper()
		root := load(t, s, h).State.Steps["S01"].ThreadID
		m, e := b.Post(ctx, bus.PostInput{Re: root, Author: "projection-test", Text: "why this way?"})
		must(t, e)
		entries, e := b.Inbox(ctx, bus.InboxQuery{Actor: "projection-test/" + actor, Limit: 100})
		must(t, e)
		return slices.ContainsFunc(entries, func(en bus.InboxEntry) bool { return en.Message.ID == m.Message.ID })
	}
	want := func(when string, heard map[string]bool) {
		t.Helper()
		for actor, w := range heard {
			if got := hears(actor); got != w {
				t.Fatalf("%s, %s hears an untagged reply: %v, want %v", when, actor, got, w)
			}
		}
	}
	claim("run-1", "trooper-test-mission-1")
	want("after the claim", map[string]bool{"captain-test-mission": false, "trooper-test-mission-1": true})
	claim("run-2", "trooper-test-mission-2")
	want("after the retry", map[string]bool{"captain-test-mission": false, "trooper-test-mission-1": false, "trooper-test-mission-2": true})
	_, e := b.Post(ctx, bus.PostInput{Re: load(t, s, h).State.Steps["S01"].ThreadID, Author: "projection-test/captain-test-mission", Text: "I'd keep it"})
	must(t, e)
	want("after the captain posts", map[string]bool{"captain-test-mission": false, "trooper-test-mission-2": true})
	move := func(status mission.AttemptStatus, whole mission.MissionStatus) {
		t.Helper()
		_, e := s.Update(h, func(r *mission.Record) error {
			r.State.Attempts[1].Status, r.State.Status = status, whole
			return nil
		})
		must(t, e)
	}
	captain := map[string]bool{"captain-test-mission": true, "trooper-test-mission-1": false, "trooper-test-mission-2": false}
	trooper := map[string]bool{"captain-test-mission": false, "trooper-test-mission-1": false, "trooper-test-mission-2": true}
	move(mission.AttemptStopped, mission.StatusStopped)
	want("while the mission is stopped", captain)
	move(mission.AttemptRunning, mission.StatusRunning)
	want("after it resumes", trooper)
	move(mission.AttemptRunning, mission.StatusParked)
	want("while it is parked with the trooper at work", trooper)
	move(mission.AttemptSucceeded, mission.StatusRunning)
	want("after the step is done", captain)
	move(mission.AttemptSucceeded, mission.StatusSucceeded)
	want("after the mission is done", captain)
	if st := load(t, s, h).State.Status; st != mission.StatusSucceeded {
		t.Fatalf("a message reopened the finished mission: %s", st)
	}
}

func TestLedgerProjectionCaptainHearsAStepNoCrewHolds(t *testing.T) {
	s, h, b := projectionFixture(t)
	_, e := s.Update(h, func(r *mission.Record) error {
		r.State.Attempts = append(r.State.Attempts, mission.Attempt{ID: "run-1", Sequence: 1, Step: "S01", Status: "running", Agent: "someone"})
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-1"}
		return nil
	})
	must(t, e)
	follows, e := b.Follows(context.Background(), "projection-test/captain-test-mission")
	must(t, e)
	if want := (bus.FollowTarget{Thread: load(t, s, h).State.Steps["S01"].ThreadID}); !slices.Contains(follows, want) {
		t.Fatalf("captain follows %+v, want %+v", follows, want)
	}
}
