package missionboard

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/define"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/app/views"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

type fakeBeats struct {
	mu    sync.Mutex
	at    map[string]time.Time
	err   error
	calls []string
}

func (b *fakeBeats) Beat(run string, at time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.at[run] = at
	return nil
}

func (b *fakeBeats) LastBeat(run string) (time.Time, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, run)
	if b.err != nil {
		return time.Time{}, false, b.err
	}
	t, ok := b.at[run]
	return t, ok, nil
}

func (b *fakeBeats) set(run string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.at[run] = at
}

func (b *fakeBeats) fail(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.err = err
}

type lab struct {
	store *missionstore.Store
	src   *Source
	beats *fakeBeats
	t0    time.Time
}

func newLab(t *testing.T) *lab {
	t.Helper()
	files, err := statefs.Open(t.TempDir())
	must(t, err)
	rt := missionstest.NewFake()
	store := &missionstore.Store{Files: files, Format: files, Edits: files, Runtime: rt, Queue: rt, Registry: rt}
	_, err = store.AddRepo("sandbox", t.TempDir(), "")
	must(t, err)
	l := &ledger.Ledger{Records: store, Repos: store, Files: store, Outbox: store, Writer: "test"}
	d := &define.Definer{Ledger: l, Records: store, Definitions: store, Files: store, Format: store}
	b := &fakeBeats{at: map[string]time.Time{}}
	return &lab{store: store, beats: b, src: &Source{Views: &views.Views{Ledger: l}, Definer: d, Beats: b, Every: 10 * time.Millisecond}, t0: time.Now().Add(-time.Hour).UTC()}
}

func (l *lab) at(d time.Duration) string { return l.t0.Add(d).Format(time.RFC3339Nano) }

func (l *lab) mission(t *testing.T, slug string, cps []mission.Checkpoint, fn func(*mission.Record)) string {
	t.Helper()
	m := mission.Mission{Repo: "sandbox", Slug: slug, Title: slug, Goal: "exercise the board", Kind: "research", Created: l.at(0), Checkpoints: cps}
	for _, title := range []string{"Draft", "Apply", "Ship"} {
		m.Steps = append(m.Steps, mission.Step{Title: title, Labels: mission.Labels{"harness": "claude", "model": "claude-opus-5-5"}, Checks: []string{"cmd: go test ./..."}})
	}
	mission.NormalizeMission(&m)
	m.ID = "mission-" + slug
	r, err := l.store.CreateQueued(m, nil)
	must(t, err)
	if fn != nil {
		_, err = l.store.Update(r.Handle, "test", func(r *mission.Record) error { fn(r); return nil })
		must(t, err)
	}
	return r.Handle
}

func (l *lab) attempt(r *mission.Record, id, step, model string, status mission.AttemptStatus) *mission.Attempt {
	r.State.Attempts = append(r.State.Attempts, mission.Attempt{ID: id, Step: step, Agent: "trooper-" + id, Status: status, Model: model,
		Harness: "claude", Started: l.at(time.Minute), Updated: l.at(time.Minute), Machine: "elsewhere"})
	ss := r.State.Steps[step]
	ss.Attempt, ss.Attempts = id, ss.Attempts+1
	r.State.Steps[step] = ss
	return &r.State.Attempts[len(r.State.Attempts)-1]
}

func (l *lab) seed(t *testing.T) {
	t.Helper()
	l.mission(t, "running", nil, func(r *mission.Record) {
		r.State.Status = mission.StatusRunning
		r.State.Sorties = []mission.Sortie{{Number: 1, Captain: "captain-running", Started: l.at(0)}}
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepPassed}
		failed := l.attempt(r, "run-1", "S02", "claude-sonnet-5-5", mission.AttemptFailed)
		failed.Verifications = []mission.Verification{{Results: []mission.CheckResult{{Check: "cmd: go test ./...", Verdict: mission.VerdictFailed}}}}
		l.attempt(r, "run-2", "S02", "claude-sonnet-5-5", mission.AttemptRunning)
		r.State.Steps["S02"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-2", Attempts: 2}
		r.State.Active, r.State.Current = "run-2", "S02"
	})
	l.mission(t, "gated", []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Ship it?"}}, func(r *mission.Record) {
		r.State.Status, r.State.Pending = mission.StatusWaiting, "C01"
		r.State.Checkpoints["C01"] = mission.CheckState{Status: mission.CheckpointPending}
	})
	l.mission(t, "fresh", nil, nil)
	l.mission(t, "finished", nil, func(r *mission.Record) { r.State.Status = mission.StatusSucceeded })
}

func cards(t *testing.T, l *lab) map[string]Card {
	t.Helper()
	all, err := l.src.List()
	must(t, err)
	out := map[string]Card{}
	for _, c := range all {
		out[c.Handle] = c
	}
	return out
}

func TestCardsSortIntoLanes(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	got := cards(t, l)
	for handle, lane := range map[string]Lane{"sandbox/running": LaneRunning, "sandbox/gated": LaneCall, "sandbox/fresh": LaneReady, "sandbox/finished": LaneDone} {
		if got[handle].Lane != lane {
			t.Fatalf("%s is in %q, want %q", handle, got[handle].Lane, lane)
		}
	}
	if g := got["sandbox/gated"].Gates; len(g) != 1 || g[0].Status != "pending" {
		t.Fatalf("gates %+v", g)
	}
}

func TestFinishedMissionLanes(t *testing.T) {
	for status, want := range map[mission.MissionStatus]Lane{
		mission.StatusFailed: LaneCall, mission.StatusSucceeded: LaneDone, mission.StatusCanceled: LaneDone,
	} {
		var r mission.Record
		r.State.Status = status
		if got := laneOf(r); got != want {
			t.Errorf("%s is in %s, want %s", status, got, want)
		}
	}
}

func TestARunningStepShowsItsModelNowAndNext(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	c := cards(t, l)["sandbox/running"]
	s := c.Steps[1]
	if !s.Live || s.Running != "claude-sonnet-5-5" || s.Model != "claude-opus-5-5" || s.Harness != "claude" || s.Agent != "trooper-run-2" || s.Frozen != "" {
		t.Fatalf("step %+v", s)
	}
	if len(s.Attempts) != 2 || !s.Attempts[1].Active || s.Attempts[0].Active {
		t.Fatalf("attempts %+v", s.Attempts)
	}
	if c.Captain != "captain-running" {
		t.Fatalf("card %+v", c)
	}
}

func TestAStoppedMissionShowsNothingRunning(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	_, err := l.store.Update("sandbox/running", "test", func(r *mission.Record) error {
		r.State.Status, r.State.Stopped = mission.StatusStopped, mission.StatusRunning
		return nil
	})
	must(t, err)
	c := cards(t, l)["sandbox/running"]
	s := c.Steps[1]
	if c.Lane != LaneReady || s.Live || s.Status != "stopped" || s.Attempts[1].Active || s.Attempts[1].Status != "stopped" || s.Attempts[0].Status != "failed" {
		t.Fatalf("lane %s, step %+v", c.Lane, s)
	}
}

func TestAnAttemptOnTheLabelledModelReadsItFromItsDefinition(t *testing.T) {
	l := newLab(t)
	h := l.mission(t, "labelled", nil, func(r *mission.Record) {
		a := l.attempt(r, "run-1", "S01", "", mission.AttemptRunning)
		a.Definition = &r.Mission.Steps[0]
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-1", Attempts: 1}
		r.State.Active = "run-1"
	})
	s := cards(t, l)[h].Steps[0]
	if !s.Live || s.Running != "claude-opus-5-5" || s.Attempts[0].Model != "claude-opus-5-5" {
		t.Fatalf("step %+v", s)
	}
}

func TestPassedStepsKeepTheirModel(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	steps := cards(t, l)["sandbox/running"].Steps
	if steps[0].Frozen == "" || steps[1].Frozen != "" || steps[2].Frozen != "" {
		t.Fatalf("frozen %q %q %q", steps[0].Frozen, steps[1].Frozen, steps[2].Frozen)
	}
	if done := cards(t, l)["sandbox/finished"].Steps[0].Frozen; done == "" {
		t.Fatal("a finished mission's step takes a new model")
	}
}

func TestCardNamesItsTicket(t *testing.T) {
	for want, ticket := range map[string]mission.Ticket{
		"#912":    {Tracker: "github", ID: "912", URL: "https://github.com/acme/app/issues/912"},
		"MOH-412": {Tracker: "linear", ID: "178ba66b-287d-4c5f-93bb-318aa4d21683", URL: "https://linear.app/acme/issue/MOH-412/crash-on-start"},
	} {
		r := mission.Record{Handle: "sandbox/x", State: mission.State{Ticket: &ticket}}
		if c := CardOf(r); c.Ticket != want || c.TicketURL != ticket.URL {
			t.Fatalf("%s: ticket %q at %q", ticket.Tracker, c.Ticket, c.TicketURL)
		}
	}
}

func TestVerifiersCarryTheLastVerdict(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	c := cards(t, l)["sandbox/running"]
	if v := c.Steps[1].Checks; len(v) != 2 || v[0].Name != "nonempty-artifact" || v[1].Name != "cmd: go test ./..." || v[1].Verdict != "" {
		t.Fatalf("the running attempt has no verdict yet, got %+v", v)
	}
	_, err := l.store.Update("sandbox/running", "test", func(r *mission.Record) error {
		r.State.Attempts[1].Verifications = []mission.Verification{{Results: []mission.CheckResult{{Check: "cmd: go test ./...", Verdict: mission.VerdictPassed}}}}
		return nil
	})
	must(t, err)
	if v := cards(t, l)["sandbox/running"].Steps[1].Checks; v[1].Verdict != "passed" {
		t.Fatalf("checks %+v", v)
	}
}

func TestSetModelWritesTheStepLabels(t *testing.T) {
	l := newLab(t)
	h := l.mission(t, "edit", nil, nil)
	must(t, l.src.SetModel(h, "S02", "codex", "gpt-5-codex"))
	s := cards(t, l)[h].Steps[1]
	if s.Harness != "codex" || s.Model != "gpt-5-codex" {
		t.Fatalf("step %+v", s)
	}
	must(t, l.src.SetModel(h, "S02", "codex", ""))
	if s := cards(t, l)[h].Steps[1]; s.Model != "" {
		t.Fatalf("an empty model keeps %q", s.Model)
	}
	if err := l.src.SetModel(h, "S02", "nope", "x"); err == nil {
		t.Fatal("an unknown harness was written")
	}
}

func TestSetJudgeModelLeavesTheRunningAttemptAlone(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	before := cards(t, l)["sandbox/running"].Steps[1]
	must(t, l.src.SetJudgeModel("sandbox/running", "S02", "claude-haiku-5-5"))
	after := cards(t, l)["sandbox/running"].Steps[1]
	if after.Judge != "claude-haiku-5-5" || after.Model != before.Model || after.Harness != before.Harness || !after.Live {
		t.Fatalf("step %+v", after)
	}
	must(t, l.src.SetJudgeModel("sandbox/running", "S02", ""))
	if s := cards(t, l)["sandbox/running"].Steps[1]; s.Judge != "" {
		t.Fatalf("an empty model keeps %q", s.Judge)
	}
	if err := l.src.SetJudgeModel("sandbox/running", "S01", "x"); err == nil {
		t.Fatal("a merged step took a judge model")
	}
}

func TestWaitWakesOnAChange(t *testing.T) {
	l := newLab(t)
	h := l.mission(t, "watch", nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, err := l.src.Wait(ctx, 0)
	must(t, err)
	done := make(chan int64, 1)
	go func() {
		next, err := l.src.Wait(ctx, v)
		if err != nil {
			t.Error(err)
		}
		done <- next
	}()
	must(t, l.src.SetModel(h, "S01", "pi", "claude-sonnet-5-5"))
	if next := <-done; next <= v {
		t.Fatalf("version %d after %d", next, v)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestStepsShowNeedsAndComeAfterThem(t *testing.T) {
	m := mission.Mission{Steps: []mission.Step{{ID: "S01", Needs: mission.Needs{"S03"}}, {ID: "S02", Needs: mission.Needs{}}, {ID: "S03", Needs: mission.Needs{"S02"}}}}
	var got []string
	for _, s := range CardOf(mission.Record{Mission: m}).Steps {
		got = append(got, s.ID+":"+strings.Join(s.Needs, ","))
	}
	if want := []string{"S02:", "S03:S02", "S01:S03"}; !slices.Equal(got, want) {
		t.Fatalf("steps %q, want %q", got, want)
	}
	for i := range m.Steps {
		m.Steps[i].Needs = nil
	}
	for _, s := range CardOf(mission.Record{Mission: m}).Steps {
		if s.Needs != nil {
			t.Fatalf("%s of a straight mission shows needs %q", s.ID, s.Needs)
		}
	}
}

func TestCardsSayWhatTheirMissionAllows(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	paused := l.mission(t, "held", nil, func(r *mission.Record) {
		r.State.Status, r.State.Stopped, r.State.Sortie = mission.StatusStopped, mission.StatusRunning, 1
	})
	cards, err := l.src.List()
	must(t, err)
	for handle, want := range map[string][]mission.Action{"sandbox/fresh": {"start", "cancel"}, paused: {"resume", "cancel"}, "sandbox/running": {"stop", "cancel"}} {
		i := slices.IndexFunc(cards, func(c Card) bool { return c.Handle == handle })
		if i < 0 || !slices.Equal(cards[i].Allows, want) {
			t.Errorf("%s allows %v, want %v", handle, cards[max(0, i)].Allows, want)
		}
	}
}

func TestABriefDefinesAMissionUnlessItChanged(t *testing.T) {
	l := newLab(t)
	base, err := l.src.Brief("sandbox/new")
	must(t, err)
	if err := l.src.Define("sandbox/new", base, base); err == nil {
		t.Fatal("the empty template was defined")
	}
	filled := strings.Replace(strings.Replace(strings.Replace(string(base), "title:", "title: New", 1), "goal:", "goal: Try it", 1), "- title:", "- title: Draft", 1)
	must(t, l.src.Define("sandbox/new", base, []byte(filled)))
	now, err := l.src.Brief("sandbox/new")
	must(t, err)
	must(t, l.src.Define("sandbox/new", now, []byte(strings.Replace(string(now), "Try it", "Try it twice", 1))))
	r, err := l.src.Views.Ledger.Load("sandbox/new")
	must(t, err)
	if r.Mission.Goal != "Try it twice" {
		t.Fatalf("goal %q", r.Mission.Goal)
	}
	if err := l.src.Define("sandbox/new", now, []byte(filled)); err == nil || !strings.Contains(err.Error(), "changed while you edited it") {
		t.Fatalf("a brief written over an older spec: %v", err)
	}
}

func (l *lab) runningStep(t *testing.T, slug string, fn func(*mission.Record, *mission.Attempt)) string {
	t.Helper()
	return l.mission(t, slug, nil, func(r *mission.Record) {
		r.State.Status = mission.StatusRunning
		a := l.attempt(r, "run-1", "S01", "claude-sonnet-5-5", mission.AttemptRunning)
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-1", Attempts: 1}
		r.State.Active, r.State.Current = "run-1", "S01"
		if fn != nil {
			fn(r, a)
		}
	})
}

func workingOf(t *testing.T, l *lab, handle string) bool {
	t.Helper()
	for _, s := range cards(t, l)[handle].Steps {
		if s.ID == "S01" {
			return s.Working
		}
	}
	t.Fatalf("%s has no S01", handle)
	return false
}

func TestAStepIsWorkingWithAFreshHeartbeat(t *testing.T) {
	for name, events := range map[string][]mission.Event{
		"no events":       nil,
		"tool-start":      {{Type: "tool-start"}},
		"tool-end":        {{Type: "tool-end"}},
		"then tool-end":   {{Type: "tool-start"}, {Type: "tool-end"}},
		"after tool-end":  {{Type: "tool-end"}, {Type: "tool-start"}},
		"session-start":   {{Type: "session-start"}},
		"note before run": {{Type: "note"}, {Type: "tool-start"}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			l.beats.set("run-1", time.Now())
			h := l.runningStep(t, "working", func(r *mission.Record, a *mission.Attempt) {
				a.Events = events
			})
			if !workingOf(t, l, h) {
				t.Fatalf("events %+v are working", events)
			}
		})
	}
}

func TestASettledStepIsNotWorkingUntilAToolStarts(t *testing.T) {
	for name, events := range map[string][]mission.Event{
		"agent-settled":              {{Type: "agent-settled"}},
		"session-end":                {{Type: "session-end"}},
		"settled then evidence":      {{Type: "agent-settled"}, {Type: "evidence"}},
		"settled then note":          {{Type: "agent-settled"}, {Type: "note"}},
		"settled then session-start": {{Type: "agent-settled"}, {Type: "session-start"}},
		"session-end then note":      {{Type: "session-end"}, {Type: "note"}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			l.beats.set("run-1", time.Now())
			h := l.runningStep(t, "settled", func(r *mission.Record, a *mission.Attempt) {
				a.Events = events
			})
			if workingOf(t, l, h) {
				t.Fatalf("events %+v are not working", events)
			}
		})
	}
	for name, events := range map[string][]mission.Event{
		"after agent-settled": {{Type: "agent-settled"}, {Type: "tool-start"}},
		"after session-end":   {{Type: "session-end"}, {Type: "tool-start"}},
		"after note":          {{Type: "agent-settled"}, {Type: "note"}, {Type: "tool-end"}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			l.beats.set("run-1", time.Now())
			h := l.runningStep(t, "started-again", func(r *mission.Record, a *mission.Attempt) {
				a.Events = events
			})
			if !workingOf(t, l, h) {
				t.Fatalf("events %+v are working", events)
			}
		})
	}
}

func TestASettledAttemptWhoseChecksAreRunningIsWorking(t *testing.T) {
	l := newLab(t)
	l.beats.set("run-1", time.Now())
	h := l.runningStep(t, "verifying", func(r *mission.Record, a *mission.Attempt) {
		a.Events = []mission.Event{{Type: "agent-settled"}}
		a.Verifying = "check-1"
	})
	if !workingOf(t, l, h) {
		t.Fatal("a settled attempt with running checks is not working")
	}
}

func TestAStepIsNotWorkingWithoutAFreshLiveProcess(t *testing.T) {
	cases := map[string]func(*lab, *mission.Record, *mission.Attempt){
		"heartbeat older than two minutes": func(l *lab, r *mission.Record, a *mission.Attempt) {
			l.beats.set("run-1", time.Now().Add(-2*time.Minute-time.Second))
		},
		"no heartbeat": func(l *lab, r *mission.Record, a *mission.Attempt) {},
		"failed heartbeat read": func(l *lab, r *mission.Record, a *mission.Attempt) {
			l.beats.set("run-1", time.Now())
			l.beats.fail(errors.New("bus down"))
		},
		"process exited": func(l *lab, r *mission.Record, a *mission.Attempt) {
			l.beats.set("run-1", time.Now())
			a.ProcessExited = true
		},
		"mission stopped": func(l *lab, r *mission.Record, a *mission.Attempt) {
			l.beats.set("run-1", time.Now())
			r.State.Status, r.State.Stopped = mission.StatusStopped, mission.StatusRunning
		},
		"no heartbeat source": func(l *lab, r *mission.Record, a *mission.Attempt) {
			l.src.Beats = nil
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			h := l.runningStep(t, "quiet", func(r *mission.Record, a *mission.Attempt) {
				a.Events = []mission.Event{{Type: "tool-start"}}
				setup(l, r, a)
			})
			if workingOf(t, l, h) {
				t.Fatalf("%s is working", name)
			}
		})
	}
}

func TestARemoteAttemptGetsTheSameWorkingAnswers(t *testing.T) {
	cases := []struct {
		name  string
		beat  bool
		event string
		stale bool
		want  bool
	}{
		{name: "fresh tool-start", beat: true, event: "tool-start", want: true},
		{name: "no events", beat: true, want: true},
		{name: "settled", beat: true, event: "agent-settled", want: false},
		{name: "stale", beat: true, event: "tool-start", stale: true, want: false},
		{name: "no beat", event: "tool-start", want: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := newLab(t)
			if c.beat {
				at := time.Now()
				if c.stale {
					at = at.Add(-2*time.Minute - time.Second)
				}
				l.beats.set("run-1", at)
			}
			h := l.runningStep(t, "remote", func(r *mission.Record, a *mission.Attempt) {
				a.Machine = "other-machine"
				if c.event != "" {
					a.Events = []mission.Event{{Type: c.event}}
				}
			})
			if got := workingOf(t, l, h); got != c.want {
				t.Fatalf("%s on another machine: working %t, want %t", c.name, got, c.want)
			}
		})
	}
}

func TestHeartbeatIsReadOnlyForActiveAttempts(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	l.beats.set("run-2", time.Now())
	_ = cards(t, l)
	if !slices.Equal(l.beats.calls, []string{"run-2"}) {
		t.Fatalf("heartbeat reads %q, want only run-2", l.beats.calls)
	}
}

func TestWaitReturnsANewVersionWhenOnlyTheHeartbeatAges(t *testing.T) {
	l := newLab(t)
	l.beats.set("run-1", time.Now())
	h := l.runningStep(t, "age", func(r *mission.Record, a *mission.Attempt) {
		a.Events = []mission.Event{{Type: "tool-start"}}
	})
	if !workingOf(t, l, h) {
		t.Fatal("the fresh attempt is not working")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, err := l.src.Wait(ctx, 0)
	must(t, err)
	done := make(chan int64, 1)
	errc := make(chan error, 1)
	go func() {
		next, err := l.src.Wait(ctx, v)
		if err != nil {
			errc <- err
			return
		}
		done <- next
	}()
	l.beats.set("run-1", time.Now().Add(-2*time.Minute-time.Second))
	select {
	case next := <-done:
		if next <= v {
			t.Fatalf("version %d after %d", next, v)
		}
	case err := <-errc:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("Wait did not return after the heartbeat aged")
	}
	if workingOf(t, l, h) {
		t.Fatal("the stale attempt is still working")
	}
}

func TestAStepSaysWhatItsAgentIsDoing(t *testing.T) {
	edit := mission.Event{Type: "tool-start", Tool: "edit", Summary: "Editing redefine.go"}
	for name, tc := range map[string]struct {
		events []mission.Event
		want   string
	}{
		"nothing yet":     {nil, ""},
		"the latest tool": {[]mission.Event{{Type: "tool-start", Tool: "read", Summary: "Reading notes.md"}, edit, {Type: "tool-end", Tool: "edit"}}, "Editing redefine.go"},
		"an older hook":   {[]mission.Event{{Type: "tool-start", Tool: "bash", Summary: "Tool call call_1"}}, "Using bash"},
		"settled":         {[]mission.Event{edit, {Type: "agent-settled"}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			h := l.runningStep(t, "doing", func(r *mission.Record, a *mission.Attempt) { a.Events = tc.events })
			if got := cards(t, l)[h].Steps[0].Doing; got != tc.want {
				t.Fatalf("doing %q, want %q", got, tc.want)
			}
		})
	}
}
