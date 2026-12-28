package tasks

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/views"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type State string

const (
	Waiting   State = "waiting"
	Ready     State = "ready"
	Claimed   State = "claimed"
	Blocked   State = "blocked"
	Completed State = "completed"
	Failed    State = "failed"
	Canceled  State = "canceled"
)

const (
	HoldReview     = "review"
	HoldNeedsInput = "needs_input"
	HoldBlocked    = "blocked"
	HoldStopped    = "stopped"
)

type Claim struct {
	Actor string
	Until time.Time
}

type Hold struct {
	Kind   string
	Reason string
}

type Task struct {
	ID        string
	Step      string
	Title     string
	Channel   string
	Labels    map[string]string
	State     State
	Owner     string
	By        string
	For       string
	Needs     []string
	Claim     *Claim
	Blocked   *Hold
	Result    string
	NextCheck time.Time
	Reason    string
	CreatedAt time.Time
	Thread    int64

	Run        string
	Checkpoint string
	Allows     []mission.Action
}

type Event struct {
	Type  string
	By    string
	At    time.Time
	Needs []string
	For   string
	Kind  string
	Note  string
	Until time.Time
}

type Source struct {
	Views *views.Views
	Bus   bus.Store
	Every time.Duration
	Now   func() time.Time

	mu      sync.Mutex
	version int64
	print   [sha256.Size]byte
	head    int64
	headSet bool
}

const DefaultEvery = 5 * time.Second

func (s *Source) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Source) List() ([]Task, error) {
	recs, e := s.Views.Ledger.List()
	if e != nil {
		return nil, e
	}
	var out []Task
	for _, r := range recs {
		for _, row := range s.Views.Rows(r) {
			out = append(out, s.task(r, row))
		}
	}
	return out, nil
}

func (s *Source) Get(id string) (Task, []Event, error) {
	handle, step, ok := cutLast(id, "/")
	if !ok {
		return Task{}, nil, mission.Problem("not_found", "task %s is not REPO/SLUG/SNN", id)
	}
	r, e := s.Views.Ledger.Load(handle)
	if e != nil {
		return Task{}, nil, e
	}
	for _, row := range s.Views.Rows(r) {
		if row.Step == step {
			return s.task(r, row), s.events(r, step), nil
		}
	}
	return Task{}, nil, mission.Problem("not_found", "%s has no step %s", handle, step)
}

func (s *Source) Wait(ctx context.Context, after int64) (int64, error) {
	for {
		if e := ctx.Err(); e != nil {
			return 0, e
		}
		v, e := s.refresh()
		if e != nil {
			return 0, e
		}
		if v > after {
			return v, nil
		}
		if e := s.sleep(ctx); e != nil {
			return 0, e
		}
	}
}

func (s *Source) refresh() (int64, error) {
	all, e := s.List()
	if e != nil {
		return 0, e
	}
	b, e := json.Marshal(all)
	if e != nil {
		return 0, e
	}
	sum := sha256.Sum256(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if sum != s.print || s.version == 0 {
		s.print = sum
		s.version++
	}
	return s.version, nil
}

func (s *Source) sleep(ctx context.Context) error {
	wctx, cancel := context.WithTimeout(ctx, cmp.Or(s.Every, DefaultEvery))
	defer cancel()
	if s.Bus != nil {
		s.mu.Lock()
		head, known := s.head, s.headSet
		s.mu.Unlock()
		var e error
		if !known {
			if head, e = s.Bus.Head(wctx); e == nil {
				s.mu.Lock()
				s.head, s.headSet = head, true
				s.mu.Unlock()
				return nil
			}
		}
		if e == nil {
			var next int64
			if next, e = s.Bus.Wait(wctx, head); e == nil {
				s.mu.Lock()
				s.head = max(s.head, next)
				s.mu.Unlock()
				return nil
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if wctx.Err() != nil {
			return nil
		}
	}
	<-wctx.Done()
	return ctx.Err()
}

func (s *Source) task(r mission.Record, row views.StepRow) Task {
	i, _ := r.Mission.StepIndex(row.Step)
	st := r.Mission.Steps[i]
	ss := r.State.Steps[st.ID]
	t := Task{
		ID:        r.Handle + "/" + st.ID,
		Step:      st.ID,
		Title:     st.Title,
		Channel:   "m/" + r.Handle,
		Labels:    maps.Clone(st.Labels),
		Needs:     needs(r, i),
		Thread:    ss.ThreadID,
		CreatedAt: parse(r.Mission.Created),
	}
	if st.Agent != "" && st.Agent != "any" {
		t.For = st.Agent
	}
	if r.State.Sortie > 0 && len(r.State.Sorties) > 0 {
		t.By = r.State.Sorties[len(r.State.Sorties)-1].Captain
	}
	last, _ := mission.FindAttempt(&r.State, ss.Attempt)
	switch {
	case ss.Status == mission.StepPassed:
		t.State, t.Result = Completed, endNote(last, "run-succeeded")
		if cp, q := pendingReview(r, st.ID); cp != "" {
			t.State, t.Blocked = Blocked, &Hold{Kind: HoldReview, Reason: cp + ": " + q}
		}
	case row.State == string(ledger.ClosedStatus):
		t.State, t.Reason = Canceled, r.State.CloseNote
	case ss.Status == mission.StepFailed:
		t.State, t.Reason = Failed, endNote(last, "run-failed")
	case last != nil && mission.Active(*last):
		t.State, t.Claim = Claimed, s.claim(*last)
		if h := hold(r, *last); h != nil {
			t.State, t.Blocked = Blocked, h
		}
	case row.State == views.StateReady || ss.Status == mission.StepRunning:
		t.State = Ready
		if last != nil && last.Status == mission.AttemptFailed {
			t.Reason = endNote(last, "run-failed")
		}
	default:
		t.State = Waiting
		if last != nil && last.Status == mission.AttemptFailed {
			t.Reason = endNote(last, "run-failed")
		}
	}
	if r.State.Status == mission.StatusParked && t.State == Ready {
		target := "its target"
		if r.State.Parked != nil && r.State.Parked.Target != "" {
			target = r.State.Parked.Target
		}
		t.State, t.Reason, t.NextCheck = Waiting, "parked · waits for "+target, r.State.NextCheck()
	}
	if r.State.Merging() && i == len(r.Mission.Steps)-1 {
		t.State, t.Reason, t.NextCheck = Waiting, "merging · "+r.MergeWait(), r.State.NextCheck()
	}
	if last != nil && mission.Active(*last) {
		t.Run = last.ID
	}
	t.Checkpoint, _ = pendingReview(r, st.ID)
	t.Allows = allows(r, t)
	return t
}

func allows(r mission.Record, t Task) []mission.Action {
	var out []mission.Action
	if (t.State == Ready || t.State == Claimed) && r.Claimable() == nil && r.HasAttemptsLeft(t.Step) == nil {
		out = append(out, "claim")
	}
	for _, event := range []string{"accept", "retry", "resume", "reopen", "cancel"} {
		if !mission.Allows(r, event, t.Step) || event == "accept" && (t.Checkpoint == "" || t.Checkpoint != r.State.Pending) {
			continue
		}
		out = append(out, mission.Action(event))
	}
	return out
}

func (s *Source) claim(a mission.Attempt) *Claim {
	c := &Claim{Actor: a.Agent}
	v, _ := s.Views.Claims.ClaimOf(a)
	beat := parse(v.HeartbeatAt)
	switch v.State {
	case claims.ClaimLive:
		c.Until = later(beat, parse(a.HeartbeatAt)).Add(ledger.LiveWindow)
		if !c.Until.After(s.now()) {
			c.Until = s.now().Add(ledger.LiveWindow)
		}
	case claims.ClaimStale:
		c.Until = beat.Add(ledger.LiveWindow)
	}
	return c
}

func hold(r mission.Record, a mission.Attempt) *Hold {
	if a.Status == mission.AttemptStopped {
		return &Hold{Kind: HoldStopped, Reason: cmp.Or(lastEvent(a, "run-stopped").Summary, "the crew is stopped")}
	}
	if r.State.Question != "" && r.State.Merge == nil {
		return &Hold{Kind: HoldNeedsInput, Reason: r.State.Question}
	}
	if n := len(a.Progress); n > 0 && a.Progress[n-1].Status.Stuck() {
		p := a.Progress[n-1]
		kind := HoldBlocked
		if p.Status == mission.ProgressNeedsInput {
			kind = HoldNeedsInput
		}
		return &Hold{Kind: kind, Reason: cmp.Or(p.Blocker, p.Summary)}
	}
	return nil
}

func pendingReview(r mission.Record, step string) (string, string) {
	if r.State.Status == ledger.ClosedStatus {
		return "", ""
	}
	for _, cp := range r.Mission.Checkpoints {
		if cp.After == step && r.State.Checkpoints[cp.ID].Status == mission.CheckpointPending {
			return cp.ID, cp.Question
		}
	}
	return "", ""
}

func (s *Source) events(r mission.Record, step string) []Event {
	i, _ := r.Mission.StepIndex(step)
	created := parse(r.Mission.Created)
	out := []Event{{Type: "created", At: created, Needs: needs(r, i)}}
	if at, ok := readyAt(r, i); ok {
		out = append(out, Event{Type: "ready", At: at})
	}
	for _, a := range r.State.Attempts {
		if a.Step != step {
			continue
		}
		out = append(out, attemptEvents(r, a, s)...)
	}
	for _, cp := range r.Mission.Checkpoints {
		if cp.After != step {
			continue
		}
		if cs := r.State.Checkpoints[cp.ID]; cs.Status == mission.CheckpointPending {
			out = append(out, Event{Type: "blocked", At: reachedAt(r, cs.Attempt), Kind: HoldReview, Note: cp.ID + ": " + cp.Question})
		}
		for _, d := range r.State.Decisions {
			if d.Checkpoint != cp.ID {
				continue
			}
			at := parse(d.At)
			out = append(out, Event{Type: "blocked", At: reachedAt(r, d.Attempt), Kind: HoldReview, Note: cp.ID + ": " + cp.Question})
			switch d.Decision {
			case mission.RulingAccept:
				out = append(out, Event{Type: "unblocked", By: d.Actor, At: at, Note: cp.ID + " accepted: " + d.Note})
			default:
				out = append(out, Event{Type: "reopened", By: d.Actor, At: at, Note: cp.ID + " sent back: " + d.Note})
			}
		}
	}
	if r.State.Status == ledger.ClosedStatus && !r.State.Passed(step) {
		out = append(out, Event{Type: "canceled", At: parse(r.State.ClosedAt), Note: r.State.CloseNote})
	}
	slices.SortStableFunc(out, func(a, b Event) int { return a.At.Compare(b.At) })
	return out
}

func attemptEvents(r mission.Record, a mission.Attempt, s *Source) []Event {
	var out []Event
	if a.RetryNote != "" {
		out = append(out, Event{Type: "reopened", At: parse(a.Started), Note: a.RetryNote})
	}
	claimed := Event{Type: "claimed", By: a.Agent, At: parse(a.Started)}
	if mission.Active(a) {
		claimed.Until = s.claim(a).Until
	}
	out = append(out, claimed)
	stuck := false
	for _, p := range a.Progress {
		switch {
		case p.Status.Stuck() && !stuck:
			kind := HoldBlocked
			if p.Status == mission.ProgressNeedsInput {
				kind = HoldNeedsInput
			}
			out = append(out, Event{Type: "blocked", By: a.Agent, At: parse(p.At), Kind: kind, Note: cmp.Or(p.Blocker, p.Summary)})
		case !p.Status.Stuck() && stuck:
			out = append(out, Event{Type: "unblocked", By: a.Agent, At: parse(p.At), Note: p.Summary})
		}
		stuck = p.Status.Stuck()
	}
	for _, ev := range a.Events {
		at := parse(ev.At)
		switch ev.Type {
		case "run-stopped":
			out = append(out, Event{Type: "blocked", At: at, Kind: HoldStopped, Note: ev.Summary})
		case "run-resumed":
			out = append(out, Event{Type: "unblocked", At: at, Note: ev.Summary})
		case "run-succeeded":
			out = append(out, Event{Type: "completed", By: a.Agent, At: at, Note: ev.Summary})
		case "run-failed":
			out = append(out, Event{Type: "failed", By: a.Agent, At: at, Note: ev.Summary})
		case "run-released", "run-interrupted":
			out = append(out, Event{Type: "released", By: a.Agent, At: at, Note: ev.Summary})
		case "run-taken-over":
			out = append(out, Event{Type: "expired", At: at, Note: ev.Summary})
		}
	}
	return out
}

func readyAt(r mission.Record, i int) (time.Time, bool) {
	if len(r.State.Sorties) == 0 {
		return time.Time{}, false
	}
	at := parse(r.State.Sorties[0].Started)
	for _, need := range r.Mission.StepNeeds(i) {
		merged, ok := mergedAt(r, need)
		if !ok {
			return time.Time{}, false
		}
		if merged.After(at) {
			at = merged
		}
	}
	return at, true
}

func mergedAt(r mission.Record, step string) (time.Time, bool) {
	if !mission.Merged(r.Mission, r.State, step) {
		return time.Time{}, false
	}
	for _, d := range slices.Backward(r.State.Decisions) {
		if d.Decision == mission.RulingAccept && d.Attempt == r.State.Steps[step].Attempt {
			return parse(d.At), true
		}
	}
	a, e := mission.FindAttempt(&r.State, r.State.Steps[step].Attempt)
	if e != nil {
		return time.Time{}, false
	}
	return parse(a.Ended), true
}

func reachedAt(r mission.Record, attempt string) time.Time {
	if a, e := mission.FindAttempt(&r.State, attempt); e == nil {
		return parse(a.Ended)
	}
	return time.Time{}
}

func needs(r mission.Record, i int) []string {
	var out []string
	for _, need := range r.Mission.StepNeeds(i) {
		out = append(out, r.Handle+"/"+need)
	}
	return out
}

func endNote(a *mission.Attempt, typ string) string {
	if a == nil {
		return ""
	}
	if ev := lastEvent(*a, typ); ev.Summary != "" {
		return ev.Summary
	}
	if n := len(a.Reports); n > 0 {
		return a.Reports[n-1].Summary
	}
	return ""
}

func lastEvent(a mission.Attempt, typ string) mission.Event {
	for _, ev := range slices.Backward(a.Events) {
		if ev.Type == typ {
			return ev
		}
	}
	return mission.Event{}
}

func parse(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return "", s, false
	}
	return s[:i], s[i+len(sep):], true
}
