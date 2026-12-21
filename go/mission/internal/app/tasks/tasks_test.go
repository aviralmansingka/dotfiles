package tasks

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/app/views"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

type host struct{}

func (host) Machine() string { return "homelab" }

type beats struct {
	mu sync.Mutex
	at map[string]time.Time
}

func (b *beats) Beat(run string, at time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.at[run] = at
	return nil
}

func (b *beats) LastBeat(run string) (time.Time, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.at[run]
	return t, ok, nil
}

type lab struct {
	store *missionstore.Store
	beats *beats
	src   *Source
	t0    time.Time
}

func newLab(t *testing.T) *lab {
	t.Helper()
	files, e := vaultfs.Open(t.TempDir())
	must(t, e)
	rt := missionstest.NewFake()
	store := &missionstore.Store{Files: files, Format: files, Edits: files, Runtime: rt, Queue: rt, Registry: rt}
	_, e = store.AddRepo("sandbox", t.TempDir(), "")
	must(t, e)
	b := &beats{at: map[string]time.Time{}}
	l := &ledger.Ledger{Records: store, Repos: store, Files: store, Outbox: store, Writer: "test"}
	v := &views.Views{Ledger: l, Claims: &claims.Claims{Ledger: l, Beats: b, Host: host{}}, Repos: store, Host: host{}}
	return &lab{store: store, beats: b, src: &Source{Views: v, Every: 10 * time.Millisecond}, t0: time.Now().Add(-3 * time.Hour).UTC()}
}

func (l *lab) at(d time.Duration) string { return l.t0.Add(d).Format(time.RFC3339Nano) }

func (l *lab) mission(t *testing.T, slug string, steps []string, cps []mission.Checkpoint, fn func(*mission.Record)) string {
	t.Helper()
	m := mission.Mission{Repo: "sandbox", Slug: slug, Title: slug, Goal: "exercise the tasks view", Kind: "research", Created: l.at(0), Checkpoints: cps}
	for _, s := range steps {
		m.Steps = append(m.Steps, mission.Step{Title: s, Labels: mission.Labels{"harness": "codex"}})
	}
	mission.NormalizeMission(&m)
	m.ID = "mission-" + slug
	r, e := l.store.CreateQueued(m, nil)
	must(t, e)
	if fn != nil {
		_, e = l.store.Update(r.Handle, "test", func(r *mission.Record) error { fn(r); return nil })
		must(t, e)
	}
	return r.Handle
}

func (l *lab) attempt(r *mission.Record, id, step, agent string, status mission.AttemptStatus, start, end time.Duration, note string) {
	a := mission.Attempt{ID: id, Step: step, Agent: agent, Status: status, Started: l.at(start), Updated: l.at(start), Machine: "elsewhere", Harness: "codex"}
	if end > 0 {
		a.Ended = l.at(end)
		a.Events = append(a.Events, mission.Event{ID: "ev-" + id, Type: "run-" + strings.ReplaceAll(string(status), "_", "-"), At: l.at(end), Summary: note})
	}
	r.State.Attempts = append(r.State.Attempts, a)
	ss := r.State.Steps[step]
	ss.Attempt, ss.Attempts = id, ss.Attempts+1
	r.State.Steps[step] = ss
}

func pass(r *mission.Record, step string) {
	ss := r.State.Steps[step]
	ss.Status = mission.StepPassed
	r.State.Steps[step] = ss
}

func (l *lab) seed(t *testing.T) {
	t.Helper()
	l.mission(t, "harness-smoke", []string{"Probe the harness", "Smoke the claim", "Run with Codex", "Report"},
		[]mission.Checkpoint{{ID: "C01", After: "S02", Kind: "human", Question: "Does the smoke look right?"}}, func(r *mission.Record) {
			r.State.Status, r.State.Sortie = mission.StatusRunning, 1
			r.State.Sorties = []mission.Sortie{{Number: 1, Captain: "captain-harness-smoke", Started: l.at(time.Minute)}}
			l.attempt(r, "run-1", "S01", "trooper-harness-smoke-1", mission.AttemptSucceeded, 2*time.Minute, 20*time.Minute, "probed")
			pass(r, "S01")
			l.attempt(r, "run-2", "S02", "trooper-harness-smoke-2", mission.AttemptSucceeded, 21*time.Minute, 40*time.Minute, "smoked")
			pass(r, "S02")
			r.State.Checkpoints["C01"] = mission.CheckState{Status: mission.CheckpointAccepted, Attempt: "run-2", Actor: "aviral", Note: "looks right"}
			r.State.Decisions = []mission.Decision{{Checkpoint: "C01", Decision: mission.RulingAccept, Attempt: "run-2", Actor: "aviral", Note: "looks right", At: l.at(45 * time.Minute)}}
			l.attempt(r, "run-3", "S03", "trooper-harness-smoke-3", mission.AttemptRunning, 50*time.Minute, 0, "")
			r.State.Steps["S03"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-3", Attempts: 1, ThreadID: 42}
			r.State.Active, r.State.Current = "run-3", "S03"
		})
	l.mission(t, "review-gate", []string{"Draft", "Ship"},
		[]mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Ship it?"}}, func(r *mission.Record) {
			r.State.Status, r.State.Sortie, r.State.Pending = mission.StatusWaiting, 1, "C01"
			l.attempt(r, "run-1", "S01", "trooper-review-gate-1", mission.AttemptSucceeded, time.Minute, 10*time.Minute, "drafted")
			pass(r, "S01")
			r.State.Checkpoints["C01"] = mission.CheckState{Status: mission.CheckpointPending, Attempt: "run-1"}
		})
	l.mission(t, "fresh", []string{"Start", "Follow"}, nil, nil)
	l.mission(t, "broken", []string{"Try"}, nil, func(r *mission.Record) {
		r.State.Status, r.State.Sortie = mission.StatusFailed, 1
		l.attempt(r, "run-1", "S01", "trooper-broken-1", mission.AttemptFailed, time.Minute, 5*time.Minute, "go test failed: TestLease")
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepFailed, Attempt: "run-1", Attempts: 1}
	})
	l.mission(t, "dropped", []string{"Never"}, nil, func(r *mission.Record) {
		r.State.Status, r.State.ClosedAt, r.State.CloseNote = mission.StatusCanceled, l.at(time.Hour), "superseded"
	})
}

func byID(t *testing.T, all []Task) map[string]Task {
	t.Helper()
	out := map[string]Task{}
	for _, task := range all {
		out[task.ID] = task
	}
	return out
}

func TestListMapsLedgerStates(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	beat := time.Now().Add(-30 * time.Second)
	must(t, l.beats.Beat("run-3", beat))
	all, e := l.src.List()
	must(t, e)
	got := byID(t, all)
	want := map[string]State{
		"sandbox/harness-smoke/S01": Completed,
		"sandbox/harness-smoke/S02": Completed,
		"sandbox/harness-smoke/S03": Claimed,
		"sandbox/harness-smoke/S04": Waiting,
		"sandbox/review-gate/S01":   Blocked,
		"sandbox/review-gate/S02":   Waiting,
		"sandbox/fresh/S01":         Ready,
		"sandbox/fresh/S02":         Waiting,
		"sandbox/broken/S01":        Failed,
		"sandbox/dropped/S01":       Canceled,
	}
	for id, state := range want {
		if got[id].State != state {
			t.Errorf("%s: state %q, want %q", id, got[id].State, state)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d tasks, want %d", len(got), len(want))
	}
	s03 := got["sandbox/harness-smoke/S03"]
	if s03.Claim == nil || s03.Claim.Actor != "trooper-harness-smoke-3" {
		t.Fatalf("S03 claim %+v", s03.Claim)
	}
	if d := s03.Claim.Until.Sub(beat.Add(ledger.LiveWindow)); d > time.Second || d < -time.Second {
		t.Errorf("S03 lease ends %v, want a heartbeat plus %v", s03.Claim.Until, ledger.LiveWindow)
	}
	if s03.Channel != "m/sandbox/harness-smoke" || s03.Step != "S03" || s03.Title != "Run with Codex" || s03.Thread != 42 {
		t.Errorf("S03 fields %+v", s03)
	}
	if !slices.Equal(s03.Needs, []string{"sandbox/harness-smoke/S02"}) || s03.Labels["harness"] != "codex" || s03.By != "captain-harness-smoke" {
		t.Errorf("S03 needs %v labels %v by %q", s03.Needs, s03.Labels, s03.By)
	}
	if r := got["sandbox/harness-smoke/S01"].Result; r != "probed" {
		t.Errorf("S01 result %q", r)
	}
	gate := got["sandbox/review-gate/S01"]
	if gate.Blocked == nil || gate.Blocked.Kind != HoldReview || gate.Blocked.Reason != "C01: Ship it?" {
		t.Errorf("review gate hold %+v", gate.Blocked)
	}
	if r := got["sandbox/broken/S01"].Reason; r != "go test failed: TestLease" {
		t.Errorf("failed reason %q", r)
	}
	if r := got["sandbox/dropped/S01"].Reason; r != "superseded" {
		t.Errorf("canceled reason %q", r)
	}
}

func TestClaimWithoutBeatsLapses(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	must(t, l.beats.Beat("run-3", time.Now().Add(-10*time.Minute)))
	got, _, e := l.src.Get("sandbox/harness-smoke/S03")
	must(t, e)
	if got.State != Claimed || got.Claim == nil || got.Claim.Until.After(time.Now()) {
		t.Fatalf("a stale claim keeps its holder with a lease in the past: %+v %+v", got, got.Claim)
	}
}

func TestBlockedOnQuestionAndStuckReport(t *testing.T) {
	l := newLab(t)
	h := l.mission(t, "asks", []string{"Ask"}, nil, func(r *mission.Record) {
		r.State.Status, r.State.Sortie = mission.StatusRunning, 1
		l.attempt(r, "run-1", "S01", "trooper-asks-1", mission.AttemptRunning, time.Minute, 0, "")
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-1", Attempts: 1}
		r.State.Active = "run-1"
		r.State.Attempts[0].Progress = []mission.Progress{{ID: "p1", At: l.at(2 * time.Minute), Status: mission.ProgressNeedsInput, Summary: "stuck", Blocker: "which branch?"}}
	})
	got, evs, e := l.src.Get(h + "/S01")
	must(t, e)
	if got.State != Blocked || got.Blocked == nil || got.Blocked.Kind != HoldNeedsInput || got.Blocked.Reason != "which branch?" {
		t.Fatalf("stuck report: %+v %+v", got, got.Blocked)
	}
	if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.Type == "blocked" && ev.Kind == HoldNeedsInput }) {
		t.Errorf("events %+v", evs)
	}
}

func TestEventsFromAttemptsCheckpointsAndDecisions(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	must(t, l.beats.Beat("run-3", time.Now()))
	_, evs, e := l.src.Get("sandbox/harness-smoke/S02")
	must(t, e)
	var types []string
	for _, ev := range evs {
		types = append(types, ev.Type)
	}
	if want := []string{"created", "ready", "claimed", "completed", "blocked", "unblocked"}; !slices.Equal(types, want) {
		t.Fatalf("S02 events %v, want %v", types, want)
	}
	if ev := evs[len(evs)-1]; ev.By != "aviral" || !strings.Contains(ev.Note, "looks right") {
		t.Errorf("decision event %+v", ev)
	}
	_, evs, e = l.src.Get("sandbox/harness-smoke/S03")
	must(t, e)
	types = nil
	for _, ev := range evs {
		types = append(types, ev.Type)
	}
	if want := []string{"created", "ready", "claimed"}; !slices.Equal(types, want) {
		t.Fatalf("S03 events %v, want %v", types, want)
	}
	if evs[1].At != l.t0.Add(45*time.Minute) {
		t.Errorf("S03 ready at %v, want the C01 decision", evs[1].At)
	}
	if evs[2].By != "trooper-harness-smoke-3" || evs[2].Until.IsZero() {
		t.Errorf("claim event %+v", evs[2])
	}
	_, evs, e = l.src.Get("sandbox/broken/S01")
	must(t, e)
	if last := evs[len(evs)-1]; last.Type != "failed" || last.Note != "go test failed: TestLease" {
		t.Errorf("failed event %+v", last)
	}
	_, evs, e = l.src.Get("sandbox/review-gate/S01")
	must(t, e)
	if last := evs[len(evs)-1]; last.Type != "blocked" || last.Kind != HoldReview {
		t.Errorf("review event %+v", last)
	}
	if _, _, e := l.src.Get("sandbox/harness-smoke/S09"); e == nil {
		t.Error("an unknown step is an error")
	}
}

func TestWaitBumpsOnlyOnLedgerChange(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	ctx := context.Background()
	v, e := l.src.Wait(ctx, 0)
	must(t, e)
	short, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancel()
	if _, e := l.src.Wait(short, v); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("Wait without a change returned %v", e)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		l.store.Update("sandbox/fresh", "test", func(r *mission.Record) error {
			r.State.CloseNote = "touched"
			r.State.Status, r.State.ClosedAt = mission.StatusCanceled, l.at(time.Hour)
			return nil
		})
	}()
	next, e := l.src.Wait(ctx, v)
	must(t, e)
	if next <= v {
		t.Fatalf("version %d after %d", next, v)
	}
}

func TestWaitWakesOnTheBus(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "bus.db")
	b, e := sqlitebus.Open(context.Background(), path, blobstore.Dir(path+".files"))
	must(t, e)
	defer b.Close()
	l.src.Bus, l.src.Every = b, time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, e := l.src.Wait(ctx, 0)
	must(t, e)
	done := make(chan int64, 1)
	go func() {
		n, _ := l.src.Wait(ctx, v)
		done <- n
	}()
	time.Sleep(50 * time.Millisecond)
	_, e = l.store.Update("sandbox/fresh", "test", func(r *mission.Record) error {
		r.State.Status, r.State.ClosedAt, r.State.CloseNote = mission.StatusCanceled, l.at(time.Hour), "dropped"
		return nil
	})
	must(t, e)
	must(t, b.CreateChannel(ctx, "m/sandbox/fresh", false, "aviral"))
	_, e = b.Post(ctx, bus.PostInput{Channel: "m/sandbox/fresh", Author: "aviral", Text: "canceled: sandbox/fresh canceled"})
	must(t, e)
	select {
	case n := <-done:
		if n <= v {
			t.Fatalf("version %d after %d", n, v)
		}
	case <-ctx.Done():
		t.Fatal("a bus post did not wake Wait")
	}
}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
