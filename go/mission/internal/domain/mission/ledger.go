package mission

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

func (m Mission) StepIndex(id string) (int, error) {
	for i, s := range m.Steps {
		if s.ID == id {
			return i, nil
		}
	}
	return -1, Problem("not_found", "step %s not found", id)
}

func (r Record) AttemptDefinition(a Attempt) Step {
	if a.Definition != nil {
		return *a.Definition
	}
	if i, _ := r.Mission.StepIndex(a.Step); i >= 0 {
		return r.Mission.Steps[i]
	}
	return Step{}
}

func AcceptCommand(handle, id, note string) string {
	if id == "" {
		id = "<review-id>"
	}
	if strings.TrimSpace(note) == "" {
		note = "Reviewed the evidence"
	}
	return fmt.Sprintf("mission accept %s %s --note %q", handle, id, note)
}

func AssignedBrief(m Mission, st Step) string {
	return fmt.Sprintf("# Assigned step: %s — %s\n\n%s\n\n## Acceptance criteria\n%s\n\n## Required checks\n%s\n\nWrite the result to MISSION_ARTIFACT. Work only on this step.\n\n## Shared mission context\n%s\n", st.ID, st.Title, cmp.Or(st.Instructions, st.Title), cmp.Or(st.Acceptance, "Produce a useful result that satisfies this step and the mission goal."), strings.Join(StepChecks(st), ", "), m.context())
}

func (s State) Passed(step string) bool { return s.Steps[step].Status == StepPassed }

func (s State) Closed() bool { return s.Status == StatusCanceled || s.Status == StatusSucceeded }

func (r Record) RequireOpen() error {
	if !r.State.Closed() {
		return nil
	}
	return Problem("closed", "mission %s is closed; start a new mission with:\n  mission define %s/NAME --file BRIEF", r.Handle, r.Mission.Repo)
}

func (r Record) RequireResumed() error {
	if r.State.Status == StatusParked {
		target := "its target"
		if r.State.Parked != nil && r.State.Parked.Target != "" {
			target = r.State.Parked.Target
		}
		return Problem("mission_parked", "%s is parked, waiting for %s; send it on with mission unpark %s --note TEXT", r.Handle, target, r.Handle)
	}
	if r.State.Status != StatusStopped {
		return nil
	}
	return Problem("mission_stopped", "%s is stopped; the general resumes it with mission resume %s", r.Handle, r.Handle)
}

func (r Record) Claimable() error {
	if e := r.RequireResumed(); e != nil {
		return e
	}
	switch r.State.Status {
	case StatusRetrying, StatusFailed:
		return Problem("invalid_move", "%s is %s; no step can be claimed", r.Handle, r.State.Status)
	}
	return nil
}

func (s *State) Listed() *Attempt {
	if s.Active == "" {
		return nil
	}
	a, e := FindAttempt(s, s.Active)
	if e != nil {
		return nil
	}
	return a
}

func (s *State) HeldRun(run string) (*Attempt, error) {
	a, e := FindAttempt(s, run)
	if e != nil {
		return nil, e
	}
	if s.Holds(*a) {
		return a, nil
	}
	if a.TakenOverBy != "" {
		return a, Problem("claim_lost", "run %s lost its claim on %s to run %s; stop working on it", a.ID, a.Step, a.TakenOverBy)
	}
	return a, Problem("claim_lost", "run %s no longer holds %s (it is %s); stop working on it", a.ID, a.Step, a.Status)
}

func (r *Record) ClaimedRun(step, run string) (*Attempt, error) {
	if run != "" {
		a, e := r.State.HeldRun(run)
		if e == nil && step != "" && a.Step != step {
			return a, Problem("claim_lost", "run %s holds %s, not %s", a.ID, a.Step, step)
		}
		return a, e
	}
	held := r.State.Held()
	if step == "" && len(held) > 1 {
		return nil, Problem("usage", "%s has %d claims; name the step", r.Handle, len(held))
	}
	if a := r.State.Claim(step); a != nil {
		return a, nil
	}
	if len(held) > 0 {
		return held[0], Problem("not_claimed", "%s has no claim; run %s holds %s", step, held[0].ID, held[0].Step)
	}
	return nil, Problem("not_claimed", "%s has no claim to end", cmp.Or(step, r.Handle))
}

func (r Record) HasAttemptsLeft(step string) error {
	if r.State.Steps[step].Attempts >= r.Mission.AttemptBudget(step) {
		return Problem("attempts_spent", "%s has no attempts left this sortie", step)
	}
	return nil
}

func (r *Record) RetryTarget(step string) (*Attempt, error) {
	old, e := FindAttempt(&r.State, r.State.Steps[step].Attempt)
	if e != nil || old.Sortie != r.State.Sortie || !old.Status.Ended() && !r.State.Holds(*old) {
		return nil, Problem("not_retryable", "%s needs a stale claim, failed attempt, or unmerged completed attempt to retry", step)
	}
	return old, nil
}

func (r Record) NextTrooper() string {
	return fmt.Sprintf("trooper-%s-%d", r.Mission.Slug, len(r.State.Attempts)+1)
}

func (r Record) DraftAttempt(st Step, a Attempt, machine string) (Attempt, error) {
	if budget := r.Mission.AttemptBudget(st.ID); r.State.Steps[st.ID].Attempts >= budget {
		return a, Problem("attempts_spent", "%s has used its %d attempts this sortie", st.ID, budget)
	}
	seq := len(r.State.Attempts) + 1
	a.ID, a.Sequence, a.Step, a.Status, a.Sortie = UID("attempt-"), seq, st.ID, AttemptRunning, r.State.Sortie
	a.Started, a.Updated, a.Machine = Now(), Now(), machine
	a.SpecHash, a.Artifact, a.Events = r.State.SpecHash, filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%03d", seq), st.Output)), []Event{}
	return a, nil
}

func (s *State) CutStepBranch(step, base string) {
	ss := s.Steps[step]
	ss.Base = base
	s.Steps[step] = ss
}

func (r *Record) StartAttempt(st Step, a Attempt, version string) *Attempt {
	ss := r.State.Steps[st.ID]
	a.Definition = &st
	a.Brief = AssignedBrief(r.Mission, st)
	if a.RetryNote != "" {
		a.Brief += "\n## What to do differently\n\n" + a.RetryNote + "\n"
	}
	a.RecordVersion(version)
	r.State.Attempts = append(r.State.Attempts, a)
	r.State.Active = a.ID
	r.State.Current = st.ID
	if r.State.Status != StatusParked {
		r.State.Status = StatusRunning
	}
	r.State.Steps[st.ID] = StepState{Status: StepRunning, Attempt: a.ID, Attempts: ss.Attempts + 1, Base: ss.Base}
	return &r.State.Attempts[len(r.State.Attempts)-1]
}

func (s *State) HandOver(from, to string) {
	if old, e := FindAttempt(s, from); e == nil {
		old.TakenOverBy = to
	}
}

func (s *State) Bind(b RuntimeBinding) { s.Runtime = &b }

func (b *RuntimeBinding) Attach(p PiAttachment) {
	b.SessionID, b.SessionFile, b.Workspace, b.Pane = p.SessionID, p.SessionFile, p.Workspace, p.Pane
}

func (s *State) MoveBranch(branch string) { s.Runtime.Branch = branch }

func (s *State) EndRun(a *Attempt, status AttemptStatus, note, heartbeat string) {
	at := Now()
	if heartbeat != "" {
		a.HeartbeatAt = heartbeat
	}
	a.Status, a.Ended, a.Updated = status, at, at
	a.Events = append(a.Events, Event{ID: UID("event-"), Type: "run-" + strings.ReplaceAll(string(status), "_", "-"), At: at, Summary: note})
	if s.Active == a.ID {
		s.Active = ""
		if held := s.Held(); len(held) > 0 {
			last := held[len(held)-1]
			s.Active, s.Current = last.ID, last.Step
			return
		}
		if s.Status != StatusParked {
			if s.Sortie == 0 {
				s.Status = StatusReady
			}
			if s.Pending != "" && s.Status == StatusRunning {
				s.Status = StatusWaiting
			}
		}
	}
}

func (s *State) returnStep(a *Attempt) {
	ss := s.Steps[a.Step]
	ss.Status, ss.Attempt = StepPending, a.ID
	s.Steps[a.Step] = ss
}

func (s *State) Release(a *Attempt, note, heartbeat string) {
	s.EndRun(a, AttemptReleased, note, heartbeat)
	s.returnStep(a)
}

func (s *State) TakeOver(a *Attempt, note, heartbeat string) {
	s.EndRun(a, AttemptTakenOver, note, heartbeat)
	s.returnStep(a)
}

func (s *State) StopRuns(note string) {
	for _, a := range s.Held() {
		if a.Status != AttemptStopped {
			a.Stop(note)
		}
	}
}

func (s State) StoppedRuns() []Attempt {
	var out []Attempt
	for _, a := range s.Attempts {
		if a.Status == AttemptStopped {
			out = append(out, a)
		}
	}
	return out
}

func (s *State) ResumeRun(id string) {
	if a, e := FindAttempt(s, id); e == nil {
		a.Resume()
	}
}

func (s *State) succeed(force bool) {
	s.Status, s.ClosedAt, s.Current = StatusSucceeded, Now(), ""
	if n := len(s.Sorties); n > 0 && (force || s.Sorties[n-1].Outcome == "") {
		s.Sorties[n-1].Outcome, s.Sorties[n-1].Ended = StatusSucceeded, s.ClosedAt
	}
}

func (s *State) nextPending() {
	s.Pending = ""
	if ids := s.PendingReviews(); len(ids) > 0 {
		s.Pending = ids[0]
	}
}

func (r *Record) advance(force bool) error {
	r.State.nextPending()
	if r.State.Status == StatusParked {
		return nil
	}
	if r.State.Active != "" {
		return nil
	}
	if r.State.Pending != "" {
		r.State.Status, r.State.Current = StatusWaiting, stepBefore(r.Mission, r.State.Pending)
		return nil
	}
	if r.State.Question != "" && r.State.Merge == nil {
		r.State.Status = StatusWaiting
		return nil
	}
	next, e := NextStep(r.Mission, r.State)
	if e == nil {
		r.State.Current = next.ID
		return nil
	}
	if de, ok := e.(*DomainError); ok && de.Code == "complete" {
		if r.Lands || r.State.Merge != nil {
			r.State.Status = r.State.awaitMerge(Now())
			return nil
		}
		r.State.succeed(force)
		return nil
	}
	return e
}

func (r *Record) PassClosed(closed []string) (bool, error) {
	s := &r.State
	behind := slices.ContainsFunc(closed, func(id string) bool {
		_, step := s.Steps[id]
		return step && !s.Passed(id)
	})
	if !behind || s.Status.Finished() || s.Active != "" || s.Pending != "" {
		return false, nil
	}
	s.pass(closed)
	return true, r.advance(false)
}

func (r *Record) CompleteRun(a *Attempt, note, heartbeat string) error {
	r.State.EndRun(a, AttemptSucceeded, note, heartbeat)
	ss := r.State.Steps[a.Step]
	ss.Status, ss.Attempt, ss.Evidence = StepPassed, a.ID, a.Artifact
	r.State.Steps[a.Step] = ss
	if cp := checkpointAfter(r.Mission, a.Step); cp != "" {
		r.State.Checkpoints[cp] = CheckState{Status: CheckpointPending, Attempt: a.ID, Evidence: a.Artifact, Hash: a.ArtifactHash}
	}
	if r.State.Status != StatusStopped {
		return r.advance(false)
	}
	r.State.Status, r.State.Stopped = cmp.Or(r.State.Stopped, StatusRunning), ""
	if e := r.advance(false); e != nil || r.State.Status.Finished() {
		return e
	}
	r.State.Status, r.State.Stopped = StatusStopped, r.State.Status
	return nil
}

func (r *Record) FailRun(a *Attempt, note, heartbeat string) error {
	if r.State.Status == StatusParked {
		return r.RequireResumed()
	}
	r.State.EndRun(a, AttemptFailed, note, heartbeat)
	ss := r.State.Steps[a.Step]
	ss.Status, ss.Attempt = StepRunning, a.ID
	r.State.Steps[a.Step] = ss
	running := *r
	running.State.Status = StatusRunning
	st, e := Transition(running, Move{Event: "fail", Step: a.Step, Note: note, At: Now()}, "captain-"+r.Mission.Slug)
	if e != nil {
		return e
	}
	if st.Status == StatusRetrying && st.Sortie == 0 {
		st.Status = StatusFailed
	}
	if st.Status == StatusFailed {
		st.ClosedAt = Now()
	}
	if ended := st.Status; ended == StatusRetrying || ended == StatusFailed {
		for _, other := range st.Held() {
			st.Release(other, a.Step+" failed its last attempt, which ended the sortie", "")
		}
		st.Status = ended
	}
	r.State = st
	return nil
}

func (r Record) UnfinishedSteps() []string {
	out := []string{}
	for _, step := range r.Mission.Steps {
		if !r.State.Passed(step.ID) {
			out = append(out, step.ID)
		}
	}
	return out
}

func openWork(held []*Attempt, steps []string) string {
	parts := []string{}
	for _, a := range held {
		parts = append(parts, "active attempt "+a.ID)
	}
	if len(steps) > 0 {
		parts = append(parts, "steps not passed: "+strings.Join(steps, ", "))
	}
	return strings.Join(parts, "; ")
}

func (r *Record) Close(note string, force bool) (bool, error) {
	if r.State.Status == StatusCanceled {
		return true, nil
	}
	open := r.UnfinishedSteps()
	if held := r.State.Held(); !force && (len(held) > 0 || len(open) > 0) {
		return false, Problem("unfinished", "%s still has open work: %s. The general can cancel it with:\n  mission cancel %s --note %q", r.Handle, openWork(held, open), r.Handle, cmp.Or(strings.TrimSpace(note), "worktree retired by /cleanup"))
	}
	r.State.Status = StatusCanceled
	r.State.ClosedAt = Now()
	r.State.CloseNote = note
	return false, nil
}

func (r *Record) Cancel(note string, beat func(run string) string) error {
	return r.end("cancel", "mission canceled: ", note, beat)
}

func (r *Record) Complete(note string, beat func(run string) string) error {
	return r.end("close", "mission closed: ", note, beat)
}

func (r *Record) end(event, why, note string, beat func(run string) string) error {
	for _, a := range r.State.Held() {
		r.State.Release(a, why+note, beat(a.ID))
	}
	state, e := Transition(*r, Move{Event: event, At: Now()}, "general")
	if e != nil {
		return e
	}
	r.State = state
	r.State.ClosedAt, r.State.CloseNote = Now(), note
	return nil
}

func (s *State) ClearClosure() { s.ClosedAt, s.CloseNote = "", "" }

func (s *State) SeatCaptain(n int, captain, session, machine string) {
	so := &s.Sorties[n-1]
	so.Captain, so.Session, so.Machine, so.Seat = captain, session, machine, nil
}

func (s *State) ReviveCaptain(n int, last, at string) bool {
	if !s.Status.Seated() || s.Sortie != n || s.Sorties[n-1].Revived != last {
		return false
	}
	s.Sorties[n-1].Revived = at
	return true
}

func (s *State) SeatTab(n int, seat Seat) { s.Sorties[n-1].Seat = &seat }

func (s State) PendingReviews() []string {
	ids := []string{}
	for id, cs := range s.Checkpoints {
		if cs.Status == CheckpointPending {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (s State) Decided(id string, ruling Ruling, actor, note string) bool {
	for _, d := range s.Decisions {
		if d.Checkpoint == id && d.Decision == ruling && d.Actor == actor && d.Note == note {
			return true
		}
	}
	return false
}

func (r *Record) Decide(id string, ruling Ruling, actor, note string) error {
	if r.State.Status == StatusParked {
		return r.RequireResumed()
	}
	cs := r.State.Checkpoints[id]
	cs.Actor = actor
	cs.Note = note
	cs.Status = CheckpointAccepted
	r.State.Status = StatusRunning
	if ruling == RulingRevise {
		cs.Status = CheckpointChangesRequested
		step := stepBefore(r.Mission, id)
		ss := r.State.Steps[step]
		ss.Status, ss.Evidence = StepPending, ""
		r.State.Steps[step] = ss
		for _, c := range r.Mission.Checkpoints {
			if r.Mission.upstream(c.After)[step] {
				other := r.State.Checkpoints[c.ID]
				other.Status = CheckpointInvalidated
				r.State.Checkpoints[c.ID] = other
			}
		}
	}
	r.State.Decisions = append(r.State.Decisions, Decision{Checkpoint: id, Decision: ruling, Attempt: cs.Attempt, EvidenceHash: cs.Hash, Actor: actor, Note: note, At: Now()})
	r.State.Checkpoints[id] = cs
	return r.advance(ruling == RulingAccept)
}

func (s *State) RefreshEvidence(checkpoint, hash string) {
	cs := s.Checkpoints[checkpoint]
	cs.Hash = hash
	s.Checkpoints[checkpoint] = cs
}

func (r Record) MissingBefore(id string) error {
	missing := []string{}
	upstream := r.Mission.upstream(id)
	for _, st := range r.Mission.Steps {
		if !upstream[st.ID] {
			continue
		}
		if !r.State.Passed(st.ID) {
			missing = append(missing, st.ID)
		}
		for _, cp := range r.Mission.Checkpoints {
			if cp.After == st.ID && r.State.Checkpoints[cp.ID].Status != CheckpointAccepted {
				missing = append(missing, cp.ID)
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	next := fmt.Sprintf("mission complete %s %s --brief FILE", r.Handle, missing[0])
	if strings.HasPrefix(missing[0], "C") {
		next = AcceptCommand(r.Handle, missing[0], "")
	}
	return Problem("step_blocked", "%s waits on %s; record the earlier steps and accept their reviews first:\n  %s", id, strings.Join(missing, ", "), next)
}

func (r *Record) Rebaseline() bool {
	if len(r.State.Attempts) > 0 || r.RequireOpen() != nil || r.DefinitionHash == r.State.SpecHash {
		return false
	}
	fresh := StateFor(r.Mission, r.DefinitionHash)
	fresh.Ticket, fresh.Outbox = r.State.Ticket, r.State.Outbox
	fresh.Revision, fresh.Runtime, fresh.Edits = r.State.Revision, r.State.Runtime, r.State.Edits
	r.State = fresh
	return true
}

const JudgeModelLabel = "judge_model"

var runsOnLabels = []string{"harness", "model", JudgeModelLabel}

func withRunsOn(old, next Step) Step {
	moved := old
	moved.Labels = maps.Clone(old.Labels)
	for _, k := range runsOnLabels {
		if v, ok := next.Labels[k]; ok {
			if moved.Labels == nil {
				moved.Labels = Labels{}
			}
			moved.Labels[k] = v
		} else {
			delete(moved.Labels, k)
		}
	}
	if len(moved.Labels) == 0 {
		moved.Labels = nil
	}
	return moved
}

func OnlyRunsOnChanged(old, next Step) bool {
	if len(next.Labels) == 0 {
		next.Labels = nil
	}
	return DefinitionHash(withRunsOn(old, next)) == DefinitionHash(next)
}

func onlyRunsOnChanged(old, next Mission) bool {
	if len(old.Steps) != len(next.Steps) {
		return false
	}
	moved := old
	moved.Steps = make([]Step, len(old.Steps))
	for i := range old.Steps {
		if old.Steps[i].ID != next.Steps[i].ID {
			return false
		}
		moved.Steps[i] = withRunsOn(old.Steps[i], next.Steps[i])
		if len(next.Steps[i].Labels) == 0 {
			next.Steps[i].Labels = nil
		}
	}
	a, _ := json.Marshal(moved)
	b, _ := json.Marshal(next)
	return string(a) == string(b)
}

func (r *Record) Redefine(next Mission, hash string) error {
	previous := r.Mission
	previous.Steps = slices.Clone(r.Mission.Steps)
	frozen := func(id string) error {
		if Merged(r.Mission, r.State, id) {
			return Problem("step_merged", "%s is merged and frozen", id)
		}
		if r.State.Steps[id].Status == StepRunning {
			return Problem("busy", "%s is running; release or complete it before editing", id)
		}
		return nil
	}
	resetReview := func(step string) {
		ss := r.State.Steps[step]
		ss.Status, ss.Evidence = StepPending, ""
		r.State.Steps[step] = ss
		for _, cp := range r.Mission.Checkpoints {
			if cp.After == step {
				r.State.Checkpoints[cp.ID] = CheckState{Status: CheckpointNotReached}
			}
		}
	}
	for _, cp := range r.Mission.Checkpoints {
		if !slices.Contains(next.Checkpoints, cp) {
			if e := frozen(cp.After); e != nil {
				return e
			}
			if r.State.Passed(cp.After) {
				resetReview(cp.After)
			}
		}
	}
	for _, cp := range next.Checkpoints {
		if !slices.Contains(r.Mission.Checkpoints, cp) {
			if e := frozen(cp.After); e != nil {
				return e
			}
		}
	}
	before := map[string]Step{}
	for i, st := range r.Mission.Steps {
		before[st.ID] = st
		if i >= len(next.Steps) || next.Steps[i].ID != st.ID {
			if e := frozen(st.ID); e != nil {
				return e
			}
		}
	}
	kept := map[string]bool{}
	edits := []StepEdit{}
	for _, st := range next.Steps {
		kept[st.ID] = true
		old, ok := before[st.ID]
		if !ok {
			r.State.Steps[st.ID] = StepState{Status: StepPending}
			r.State.recordFix(st)
			continue
		}
		if DefinitionHash(old) == DefinitionHash(st) {
			continue
		}
		if r.State.Steps[st.ID].Status == StepRunning && OnlyRunsOnChanged(old, st) {
			edits = append(edits, StepEdit{Step: st.ID, At: Now(), Before: old, After: st})
			continue
		}
		if e := frozen(st.ID); e != nil {
			return e
		}
		resetReview(st.ID)
		edits = append(edits, StepEdit{Step: st.ID, At: Now(), Before: old, After: st})
	}
	for id := range before {
		if !kept[id] {
			if e := frozen(id); e != nil {
				return e
			}
			delete(r.State.Steps, id)
		}
	}
	cps := map[string]bool{}
	for _, cp := range next.Checkpoints {
		cps[cp.ID] = true
		if _, ok := r.State.Checkpoints[cp.ID]; !ok {
			r.State.Checkpoints[cp.ID] = CheckState{Status: CheckpointNotReached}
		}
	}
	for id := range r.State.Checkpoints {
		if !cps[id] {
			delete(r.State.Checkpoints, id)
		}
	}
	if e := r.RequireOpen(); e != nil {
		return e
	}
	r.Mission = next
	if r.State.Checkpoints[r.State.Pending].Status != CheckpointPending {
		r.State.nextPending()
	}
	if r.State.Status == StatusWaiting && r.State.Pending == "" && r.State.Question == "" || r.State.Merging() && r.State.underway(next) == StatusRunning {
		r.State.Status = r.State.underway(next)
	}
	if r.State.Active == "" {
		if next, e := NextStep(r.Mission, r.State); e == nil {
			r.State.Current = next.ID
		}
	}
	r.State.Edits = append(r.State.Edits, edits...)
	if onlyRunsOnChanged(previous, next) {
		for i := range r.State.Attempts {
			if a := &r.State.Attempts[i]; a.SpecHash == r.State.SpecHash {
				a.SpecHash = hash
			}
		}
	}
	r.State.SpecHash = hash
	return nil
}

func (r *Record) AdoptAttempts(found []Attempt) int {
	if len(found) == 0 {
		return 0
	}
	r.State.Attempts = append(r.State.Attempts, found...)
	sort.Slice(r.State.Attempts, func(i, j int) bool { return r.State.Attempts[i].Sequence < r.State.Attempts[j].Sequence })
	for _, a := range r.State.Attempts {
		if a.Status != AttemptSucceeded || len(a.Verifications) == 0 || r.State.Passed(a.Step) {
			continue
		}
		if AllPassed(a.Verifications[len(a.Verifications)-1], r.AttemptDefinition(a)) {
			r.State.Steps[a.Step] = StepState{Status: StepPassed, Attempt: a.ID, Evidence: a.Artifact}
		}
	}
	owners := []string{}
	for i := len(r.State.Attempts) - 1; i >= 0; i-- {
		a := &r.State.Attempts[i]
		if !Active(*a) || r.State.Passed(a.Step) {
			continue
		}
		up := r.Mission.upstream(a.Step)
		owner := slices.IndexFunc(owners, func(id string) bool {
			o, _ := FindAttempt(&r.State, id)
			return o.Step == a.Step || up[o.Step] || r.Mission.upstream(o.Step)[a.Step]
		})
		if owner < 0 {
			if len(owners) == 0 {
				r.State.Active, r.State.Current = a.ID, a.Step
				if r.State.Status != StatusParked {
					r.State.Status = StatusRunning
				}
			}
			owners = append(owners, a.ID)
			r.State.Steps[a.Step] = StepState{Status: StepRunning, Attempt: a.ID}
			continue
		}
		a.Status = AttemptInterrupted
		a.Ended, a.Updated = Now(), Now()
		a.Note("Repair closed this attempt: attempt " + owners[owner] + " owns the ledger")
		if r.State.Steps[a.Step].Status != StepRunning {
			r.State.Steps[a.Step] = StepState{Status: StepFailed, Attempt: a.ID}
		}
	}
	return len(found)
}

func (s *State) OpenThread(step string, id int64) (int64, bool) {
	ss := s.Steps[step]
	if ss.ThreadID != 0 {
		return ss.ThreadID, false
	}
	ss.ThreadID = id
	s.Steps[step] = ss
	return id, true
}

func (s *State) KeepThreads(before map[string]StepState) {
	for id, ss := range s.Steps {
		if ss.ThreadID == 0 {
			ss.ThreadID = before[id].ThreadID
			s.Steps[id] = ss
		}
	}
}

func (m Mission) context() string {
	if strings.Contains(m.Body, m.Goal) {
		return m.Body
	}
	return strings.TrimSpace(m.Goal + "\n\n" + m.Body)
}
