package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	dispatchapp "mission.local/prototype/internal/app/dispatch"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/domain/mission"
)

const wokenActor = "aviral/" + openTrooper

func newWakeDesk(t *testing.T) (*openDesk, *dispatchapp.LedgerCrew) {
	t.Helper()
	d := newOpenDesk(t)
	d.finish(t)
	gitFixture(t, d.worktree, "switch", "step/test-mission-S02")
	d.ledger(t, func(r *mission.Record) {
		r.State.Runtime = &mission.RuntimeBinding{Machine: d.s.Git.Machine(), Cwd: d.worktree, Branch: "mission/test-mission"}
		r.State.Attempts = append(r.State.Attempts, mission.Attempt{ID: "run-2", Step: "S02", Agent: "trooper-test-mission-2", Status: mission.AttemptRunning, Machine: d.s.Git.Machine(), Harness: "claude", SessionID: "sess-2", Cwd: d.worktree, Branch: "step/test-mission-S02", Started: "2026-12-21T11:00:00Z"})
	})
	return d, &dispatchapp.LedgerCrew{Worktree: d.s.worktree(), Agents: d.s.agents()}
}

func enter(t *testing.T, crew *dispatchapp.LedgerCrew, actor, session string) dispatchapp.Room {
	t.Helper()
	w, found, e := crew.Latest(actor)
	must(t, e)
	if !found {
		t.Fatalf("no attempt of %s", actor)
	}
	room, e := crew.Enter(actor, session, "", w)
	must(t, e)
	return room
}

func TestWokenTrooperNeverEntersTheLiveStepsWorktree(t *testing.T) {
	d, crew := newWakeDesk(t)
	live := filepath.Join(d.worktree, "live.txt")
	must(t, os.WriteFile(live, []byte("S02 in progress"), 0o600))
	first, second := enter(t, crew, wokenActor, "sess-1"), enter(t, crew, wokenActor, "sess-1")
	want := d.worktree + "-S01-revive"
	if first.Cwd != want || second.Cwd != want || first.Session != "sess-1" || !strings.Contains(first.Note, "don't commit here") {
		t.Fatalf("rooms = %+v %+v", first, second)
	}
	if head := gitFixture(t, want, "rev-parse", "HEAD"); head != d.stepTip {
		t.Fatalf("the copy holds %s, want S01's %s", head, d.stepTip)
	}
	if _, e := os.Stat(filepath.Join(want, "live.txt")); !os.IsNotExist(e) {
		t.Fatalf("the copy sees the live step's files: %v", e)
	}
	first.Leave()
	if _, e := os.Stat(want); e != nil {
		t.Fatalf("the copy went away under the second thread: %v", e)
	}
	second.Leave()
	if _, e := os.Stat(want); !os.IsNotExist(e) {
		t.Fatalf("a clean copy is removed after the last turn: %v", e)
	}
	if b, e := os.ReadFile(live); e != nil || string(b) != "S02 in progress" || gitFixture(t, d.worktree, "branch", "--show-current") != "step/test-mission-S02" {
		t.Fatalf("the live step's worktree changed: %q %v", b, e)
	}
}

func TestWokenTrooperLeavesAnIdleWorktreeFreeForTheNextStep(t *testing.T) {
	d, crew := newWakeDesk(t)
	gitFixture(t, d.worktree, "switch", "step/test-mission-S01")
	d.ledger(t, func(r *mission.Record) { r.State.Attempts = r.State.Attempts[:1] })
	room := enter(t, crew, wokenActor, "sess-1")
	defer room.Leave()
	if room.Cwd == d.worktree {
		t.Fatal("the next step can start while the woken trooper works in its worktree")
	}
}

func TestLiveTrooperIsWokenInItsOwnWorktree(t *testing.T) {
	d, crew := newWakeDesk(t)
	room := enter(t, crew, "aviral/trooper-test-mission-2", "sess-2")
	room.Leave()
	if room.Cwd != d.worktree || room.Session != "sess-2" || room.Note != "" {
		t.Fatalf("room = %+v", room)
	}
}

func TestWokenTrooperUsesTheMissionBranchOnceItsStepIsMerged(t *testing.T) {
	d, crew := newWakeDesk(t)
	gitFixture(t, d.worktree, "branch", "-D", "step/test-mission-S01")
	room := enter(t, crew, wokenActor, "sess-1")
	defer room.Leave()
	if head, want := gitFixture(t, room.Cwd, "rev-parse", "HEAD"), gitFixture(t, d.worktree, "rev-parse", "mission/test-mission"); head != want {
		t.Fatalf("the copy holds %s, want the mission branch's %s", head, want)
	}
}

func TestWokenTroopersEditsWaitForItsNextTurn(t *testing.T) {
	d, crew := newWakeDesk(t)
	room := enter(t, crew, wokenActor, "sess-1")
	must(t, os.WriteFile(filepath.Join(room.Cwd, "idea.txt"), []byte("try this"), 0o600))
	room.Leave()
	gitFixture(t, d.worktree, "branch", "-D", "step/test-mission-S01")
	again := enter(t, crew, wokenActor, "sess-1")
	defer again.Leave()
	if b, e := os.ReadFile(filepath.Join(again.Cwd, "idea.txt")); e != nil || string(b) != "try this" {
		t.Fatalf("the kept copy lost its edits: %q %v", b, e)
	}
}

func TestWokenTrooperKeepsItsStepsModel(t *testing.T) {
	d, crew := newWakeDesk(t)
	for _, c := range []struct{ ran, want string }{{"", "haiku"}, {"opus", "opus"}} {
		d.ledger(t, func(r *mission.Record) {
			a := &r.State.Attempts[0]
			a.Model, a.Definition = c.ran, &mission.Step{ID: "S01", Labels: mission.Labels{"model": "haiku"}}
		})
		w, _, e := crew.Latest(wokenActor)
		must(t, e)
		woken, e := d.s.agents().Revival(openTrooper, d.worktree)
		must(t, e)
		if w.Model != c.want || !strings.HasPrefix(strings.Join(woken.Argv, " "), "claude --model "+c.want+" ") {
			t.Fatalf("a run on %q wakes on %q and revives as %q, want %s", c.ran, w.Model, woken.Argv, c.want)
		}
	}
}

func TestPiSessionMovesIntoTheCopy(t *testing.T) {
	d, crew := newWakeDesk(t)
	pi, e := harness.Named("pi")
	must(t, e)
	session := pi.NewSession(d.worktree)
	must(t, os.MkdirAll(filepath.Dir(session), 0o700))
	original := `{"type":"session","version":3,"id":"pi-1","cwd":"` + d.worktree + `"}` + "\n" + `{"type":"message","id":"m1"}` + "\n"
	must(t, os.WriteFile(session, []byte(original), 0o600))
	d.ledger(t, func(r *mission.Record) { r.State.Attempts[0].Harness, r.State.Attempts[0].SessionID = "pi", session })
	room := enter(t, crew, wokenActor, session)
	header, e := d.s.Sessions.SessionHeader(room.Session)
	must(t, e)
	moved, e := os.ReadFile(room.Session)
	must(t, e)
	if room.Session == session || header.ID != "pi-1" || header.Cwd != room.Cwd || !strings.HasSuffix(string(moved), `{"type":"message","id":"m1"}`+"\n") {
		t.Fatalf("pi works in its session's cwd, so the moved session must name the copy: %s\n%s", room.Session, moved)
	}
	must(t, os.WriteFile(room.Session, append(moved, []byte(`{"type":"message","id":"m2"}`+"\n")...), 0o600))
	room.Leave()
	for _, resumed := range []string{session, room.Session} {
		next := enter(t, crew, wokenActor, resumed)
		b, _ := os.ReadFile(next.Session)
		next.Leave()
		if next.Session != room.Session || !strings.Contains(string(b), `"m2"`) {
			t.Fatalf("resuming %s lost the last turn: %s\n%s", resumed, next.Session, b)
		}
	}
	if b, _ := os.ReadFile(session); string(b) != original {
		t.Fatalf("the original session changed: %s", b)
	}
	v := d.open(t, openTrooper, "aviral")
	woken, e := d.s.agents().Revival(openTrooper, v.Worktree)
	must(t, e)
	if v.Worktree != room.Cwd || !strings.HasSuffix(strings.Join(woken.Argv, " "), "--session "+room.Session) {
		t.Fatalf("O resumes the same moved session in the copy: %+v %q", v, woken.Argv)
	}
	if env := strings.Join(woken.Env, "\n"); !strings.Contains(env, "MISSION_REVIVED=You were woken to talk about S01 of "+d.h) || !strings.Contains(env, "don't commit here") {
		t.Fatalf("pi hears where it is from its extension, without a turn: %s", env)
	}
}
