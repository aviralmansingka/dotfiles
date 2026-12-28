package missionboard

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"mission.local/prototype/internal/app/define"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/proposals"
	"mission.local/prototype/internal/app/trackersync"
	"mission.local/prototype/internal/app/views"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

type Lane string

const (
	LaneCall    Lane = "call"
	LaneRunning Lane = "running"
	LaneReady   Lane = "ready"
	LaneDone    Lane = "done"
)

type Card struct {
	Handle    string
	Repo      string
	Title     string
	Goal      string
	Status    string
	Lane      Lane
	Tracker   string
	Ticket    string
	TicketURL string
	Captain   string
	Revision  int
	Created   time.Time
	Steps     []Step
	Gates     []Gate
	Conflict  []Change
	Target    string
	Parked    string
	Merging   string
	PullURL   string
	NextCheck time.Time
	Waiting   int
	SyncError string
	Edits     []proposals.Note
	Allows    []mission.Action
}

type Change struct {
	Part    string
	Mission string
	Tracker string
}

type Step struct {
	ID         string
	Title      string
	Needs      []string
	Status     string
	Harness    string
	Model      string
	Running    string
	Doing      string
	Live       bool
	Working    bool
	Frozen     string
	Judge      string
	Judged     string
	Agent      string
	Budget     int
	Acceptance string
	Checks     []Check
	Attempts   []Attempt
	Retry      bool
}

type Check struct {
	Name    string
	Verdict string
}

type Attempt struct {
	ID      string
	Model   string
	Agent   string
	Status  string
	Note    string
	Started time.Time
	Ended   time.Time
	Active  bool
}

type Gate struct {
	ID       string
	After    string
	Question string
	Status   string
}

const DefaultHarness = "pi"

type Source struct {
	Views   *views.Views
	Definer *define.Definer
	Edits   *proposals.Proposals
	Bus     bus.Store
	Beats   bus.Heartbeats
	Outbox  missions.Outbox
	Repos   missions.Repos
	Every   time.Duration

	mu      sync.Mutex
	version int64
	print   [sha256.Size]byte
	threads map[string][]proposals.Note
	rev     int64
}

const DefaultEvery = 5 * time.Second

func (s *Source) List() ([]Card, error) {
	recs, err := s.Views.Ledger.List()
	if err != nil {
		return nil, err
	}
	var lags []trackersync.Lag
	if s.Outbox != nil && s.Repos != nil {
		if lags, err = trackersync.Behind(context.Background(), s.Outbox, s.Repos, time.Now()); err != nil {
			return nil, err
		}
	}
	edits, err := s.edits(context.Background())
	if err != nil {
		return nil, err
	}
	out := make([]Card, 0, len(recs))
	for _, r := range recs {
		c := CardOf(r)
		for i := range c.Steps {
			c.Steps[i].Working = s.stepWorking(r, c.Steps[i].ID)
		}
		c.Edits = proposals.Aged(edits[r.Handle], r)
		for _, l := range lags {
			if l.Handle == c.Handle {
				c.Target, c.Waiting, c.SyncError = l.Target, l.Writes, l.Error
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Source) edits(ctx context.Context) (map[string][]proposals.Note, error) {
	if s.Edits == nil || s.Bus == nil {
		return nil, nil
	}
	rev, err := s.Bus.Rev(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	threads, fresh := s.threads, s.threads != nil && s.rev == rev
	s.mu.Unlock()
	if fresh {
		return threads, nil
	}
	if threads, err = s.Edits.Threads(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.threads, s.rev = threads, rev
	s.mu.Unlock()
	return threads, nil
}

const newBrief = `---
title:
goal:
kind: implementation
steps:
- title:
  instructions:
  acceptance:
  checks: ["cmd: true"]
checkpoints: []
---

`

func (s *Source) Brief(handle string) ([]byte, error) {
	if _, _, err := mission.SplitHandle(handle); err != nil {
		return nil, err
	}
	b, err := s.Definer.Brief(handle)
	var problem *mission.DomainError
	if errors.As(err, &problem) && problem.Code == "not_found" {
		return []byte(newBrief), nil
	}
	return b, err
}

func (s *Source) Define(handle string, base, brief []byte) error {
	now, err := s.Brief(handle)
	if err != nil {
		return err
	}
	if !bytes.Equal(now, base) {
		return mission.Problem("brief_changed", "%s changed while you edited it", handle)
	}
	m, err := s.Definer.Read(handle, brief)
	if err != nil {
		return err
	}
	_, err = s.Definer.Define(handle, m, "")
	return err
}

func (s *Source) SetModel(handle, step, harness, model string) error {
	if err := mission.CheckHarness(mission.RoleTrooper, harness); err != nil {
		return err
	}
	r, err := s.Views.Ledger.Load(handle)
	if err != nil {
		return err
	}
	i, err := r.Mission.StepIndex(step)
	if err != nil {
		return err
	}
	next := labelled(r.Mission.Steps[i], "model", model)
	next.Labels["harness"] = harness
	_, err = s.Definer.EditStep(handle, step, next, r.State.Revision, false)
	return err
}

func (s *Source) SetJudgeModel(handle, step, model string) error {
	r, err := s.Views.Ledger.Load(handle)
	if err != nil {
		return err
	}
	i, err := r.Mission.StepIndex(step)
	if err != nil {
		return err
	}
	if why := judgedAlready(r, step); why != "" {
		return mission.Problem("step_merged", "%s keeps its judge: %s", step, why)
	}
	_, err = s.Definer.EditStep(handle, step, labelled(r.Mission.Steps[i], mission.JudgeModelLabel, model), r.State.Revision, false)
	return err
}

func labelled(st mission.Step, key, value string) mission.Step {
	st.Labels = maps.Clone(st.Labels)
	if st.Labels == nil {
		st.Labels = mission.Labels{}
	}
	if value == "" {
		delete(st.Labels, key)
	} else {
		st.Labels[key] = value
	}
	return st
}

func (s *Source) Wait(ctx context.Context, after int64) (int64, error) {
	head := int64(-1)
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		v, err := s.refresh()
		if err != nil {
			return 0, err
		}
		if v > after {
			return v, nil
		}
		head = s.sleep(ctx, head)
	}
}

func (s *Source) refresh() (int64, error) {
	all, err := s.List()
	if err != nil {
		return 0, err
	}
	b, err := json.Marshal(all)
	if err != nil {
		return 0, err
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

func (s *Source) sleep(ctx context.Context, head int64) int64 {
	wctx, cancel := context.WithTimeout(ctx, cmp.Or(s.Every, DefaultEvery))
	defer cancel()
	if s.Bus != nil {
		if head < 0 {
			if h, err := s.Bus.Head(wctx); err == nil {
				return h
			}
		} else if next, err := s.Bus.Wait(wctx, head); err == nil {
			return max(head, next)
		}
	}
	<-wctx.Done()
	return head
}

func CardOf(r mission.Record) Card {
	c := Card{
		Handle: r.Handle, Repo: r.Mission.Repo, Title: r.Mission.Title, Goal: r.Mission.Goal,
		Status: string(r.State.Status), Lane: laneOf(r), Revision: r.State.Revision, Created: parse(r.Mission.Created),
	}
	for _, event := range []string{"start", "stop", "resume", "reopen", "cancel"} {
		if mission.Allows(r, event, "") {
			c.Allows = append(c.Allows, mission.Action(event))
		}
	}
	if t := r.State.Ticket; t != nil {
		c.Tracker, c.TicketURL, c.Ticket = t.Tracker, t.URL, ticketName(*t)
		if t.Conflict != nil && !r.State.Status.Finished() {
			for _, ch := range t.Conflict.Changes {
				c.Conflict = append(c.Conflict, Change(ch))
			}
		}
	}
	if n := len(r.State.Sorties); n > 0 {
		c.Captain = r.State.Sorties[n-1].Captain
	}
	if r.State.Status == mission.StatusParked && r.State.Parked != nil {
		c.Parked = r.State.Parked.Target
	}
	if !r.State.Status.Finished() {
		c.Merging, c.PullURL, c.NextCheck = r.MergeWait(), r.State.PullRequestURL(), r.State.NextCheck()
	}
	for i, st := range r.Mission.Steps {
		s := stepOf(r, st)
		if r.Mission.Branching() {
			s.Needs = r.Mission.StepNeeds(i)
		}
		c.Steps = append(c.Steps, s)
	}
	c.Steps = needsFirst(c.Steps)
	for _, cp := range r.Mission.Checkpoints {
		c.Gates = append(c.Gates, Gate{ID: cp.ID, After: cp.After, Question: cp.Question,
			Status: string(cmp.Or(r.State.Checkpoints[cp.ID].Status, mission.CheckpointNotReached))})
	}
	return c
}

func needsFirst(steps []Step) []Step {
	rest, out, placed := slices.Clone(steps), make([]Step, 0, len(steps)), map[string]bool{}
	for len(rest) > 0 {
		i := max(0, slices.IndexFunc(rest, func(s Step) bool {
			return !slices.ContainsFunc(s.Needs, func(n string) bool { return !placed[n] })
		}))
		placed[rest[i].ID] = true
		out, rest = append(out, rest[i]), slices.Delete(rest, i, i+1)
	}
	return out
}

func ticketName(t mission.Ticket) string {
	if t.Tracker == "github" && t.ID != "" {
		return "#" + t.ID
	}
	if _, rest, ok := strings.Cut(t.URL, "/issue/"); ok && t.Tracker == "linear" {
		key, _, _ := strings.Cut(rest, "/")
		return key
	}
	return t.ID
}

func laneOf(r mission.Record) Lane {
	st := r.State.Status
	switch {
	case st.Completed():
		return LaneDone
	case st == mission.StatusFailed:
		return LaneCall
	case r.State.Ticket != nil && r.State.Ticket.Conflict != nil:
		return LaneCall
	case r.State.Pending != "" || r.State.Question != "" && st != mission.StatusRunning || st == mission.StatusWaiting:
		return LaneCall
	}
	for _, cs := range r.State.Checkpoints {
		if cs.Status == mission.CheckpointPending {
			return LaneCall
		}
	}
	if st == mission.StatusStopped {
		return LaneReady
	}
	if r.State.Active != "" || st == mission.StatusRunning || st == mission.StatusRetrying || r.State.AwaitsOutside() {
		return LaneRunning
	}
	return LaneReady
}

func stepOf(r mission.Record, st mission.Step) Step {
	ss := r.State.Steps[st.ID]
	stopped := r.State.Status == mission.StatusStopped
	shown := func(status string, open bool) string {
		if stopped && open {
			return string(mission.StatusStopped)
		}
		return status
	}
	s := Step{
		ID: st.ID, Title: st.Title, Status: shown(string(cmp.Or(ss.Status, mission.StepPending)), ss.Status == mission.StepRunning),
		Harness: cmp.Or(st.Labels["harness"], DefaultHarness), Model: st.Labels["model"],
		Judge: st.Labels[mission.JudgeModelLabel], Judged: judgedAlready(r, st.ID),
		Budget: r.Mission.AttemptBudget(st.ID), Acceptance: st.Acceptance,
	}
	var last *mission.Attempt
	for i := range r.State.Attempts {
		a := &r.State.Attempts[i]
		if a.Step != st.ID {
			continue
		}
		last = a
		at := Attempt{ID: a.ID, Model: a.RunModel(), Agent: a.Agent, Status: shown(string(a.Status), mission.Active(*a)), Note: a.RetryNote,
			Started: parse(a.Started), Ended: parse(a.Ended), Active: mission.Active(*a) && !stopped}
		s.Attempts = append(s.Attempts, at)
		if at.Active {
			s.Live, s.Running, s.Agent = true, at.Model, a.Agent
			s.Doing = doing(a.Events)
		}
	}
	s.Checks = checksOf(st, last)
	s.Frozen, s.Retry = frozenBy(r, st.ID), mission.Allows(r, "retry", st.ID)
	return s
}

func doing(events []mission.Event) string {
	for _, e := range slices.Backward(events) {
		switch e.Type {
		case "agent-settled", "session-end":
			return ""
		case "tool-start":
			if e.Summary == "" || strings.HasPrefix(e.Summary, "Tool call ") {
				return strings.TrimSpace("Using " + e.Tool)
			}
			return e.Summary
		}
	}
	return ""
}

func (s *Source) stepWorking(r mission.Record, step string) bool {
	if r.State.Status == mission.StatusStopped || r.State.AwaitsOutside() {
		return false
	}
	var active *mission.Attempt
	for i := range r.State.Attempts {
		if a := &r.State.Attempts[i]; a.Step == step && mission.Active(*a) {
			active = a
		}
	}
	if active == nil || active.Status != mission.AttemptRunning || active.ProcessExited {
		return false
	}
	if !attemptBusy(active) || s.Beats == nil {
		return false
	}
	beat, ok, err := s.Beats.LastBeat(active.ID)
	if err != nil || !ok || time.Since(beat) >= ledger.LiveWindow {
		return false
	}
	return true
}

func attemptBusy(a *mission.Attempt) bool {
	if a.Verifying != "" {
		return true
	}
	last := ""
	for _, e := range a.Events {
		switch e.Type {
		case "tool-start", "tool-end", "agent-settled", "session-end":
			last = e.Type
		}
	}
	return last != "agent-settled" && last != "session-end"
}

func judgedAlready(r mission.Record, step string) string {
	switch {
	case r.State.Status.Finished():
		return "the mission is " + string(r.State.Status)
	case mission.Merged(r.Mission, r.State, step):
		return "it is merged and frozen"
	}
	return ""
}

func frozenBy(r mission.Record, step string) string {
	if why := judgedAlready(r, step); why != "" {
		return why
	}
	switch {
	case r.State.Steps[step].Status == mission.StepPassed:
		return "it passed; a new model would rerun it, so reopen it first"
	}
	return ""
}

func checksOf(st mission.Step, last *mission.Attempt) []Check {
	verdicts := map[string]string{}
	if last != nil && len(last.Verifications) > 0 {
		for _, res := range last.Verifications[len(last.Verifications)-1].Results {
			verdicts[res.Check] = string(res.Verdict)
		}
	}
	names := mission.StepChecks(st)
	out := make([]Check, 0, len(names))
	for _, n := range names {
		out = append(out, Check{Name: n, Verdict: verdicts[n]})
	}
	return out
}

func parse(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}
