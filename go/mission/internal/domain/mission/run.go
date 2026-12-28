package mission

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	eventLimit    = 4096
	progressLimit = 1024
)

type JudgeRef struct {
	ID   string
	File string
}

var hookEvents = map[string]bool{"session-start": true, "agent-end": true, "agent-settled": true, "tool-start": true, "tool-end": true, "session-end": true, "process-start": true, "process-exit": true, "note": true, "question": true}

func CheckHook(ev Event) error {
	if !hookEvents[ev.Type] {
		return Problem("invalid_event", "unsupported lifecycle event %s", ev.Type)
	}
	if len(ev.Summary) > 4000 {
		return Problem("too_large", "event summary exceeds 4000 characters")
	}
	return nil
}

func (e Event) Settles() bool {
	return e.Type == "agent-end" || e.Type == "agent-settled" || e.Type == "session-end"
}

func CheckProgress(p Progress, paths int, actor string) error {
	if p.ID == "" || p.Summary == "" || len(p.Summary)+len(p.Next)+len(p.Blocker) > 8000 || paths > 16 {
		return Problem("usage", "progress needs a stable event-id, summary, and at most 16 evidence paths (8000 characters total)")
	}
	if len(actor) > 64 {
		return Problem("usage", "--actor names one trooper in at most 64 characters")
	}
	if !p.Status.Valid() {
		return Problem("usage", "progress status must be working, blocked, needs-input, or ready")
	}
	if p.Status.Stuck() && p.Blocker == "" {
		return Problem("usage", "blocked progress needs --blocker")
	}
	return nil
}

func (a *Attempt) event(typ, summary string) {
	a.Events = append(a.Events, Event{ID: UID("event-"), Type: typ, At: Now(), Summary: summary})
}

func (a *Attempt) Note(summary string) { a.event("note", summary) }

func (a Attempt) ProgressSeen(id, finger string) (bool, error) {
	for _, old := range a.Progress {
		if old.ID == id {
			if old.Fingerprint != finger {
				return true, Problem("event_conflict", "progress id reused with different content")
			}
			return true, nil
		}
	}
	return false, nil
}

func (a Attempt) RoomForProgress(judged bool) error {
	if len(a.Progress) >= progressLimit {
		return Problem("event_limit", "attempt progress limit reached")
	}
	if judged && len(a.Events) >= eventLimit {
		return Problem("event_limit", "attempt event limit reached")
	}
	return nil
}

func (a Attempt) RoomForEvents(n int) error {
	if len(a.Events)+n > eventLimit {
		return Problem("event_limit", "attempt event limit reached")
	}
	return nil
}

func (a *Attempt) report(p Progress, actor string) {
	if actor == "" {
		return
	}
	report := Report{ID: p.ID, Trooper: actor, Status: p.Status, Summary: p.Summary, Next: p.Next, At: p.At}
	for i, old := range a.Reports {
		if old.Trooper == actor {
			a.Reports[i] = report
			return
		}
	}
	a.Reports = append(a.Reports, report)
}

func (s *State) RecordProgress(a *Attempt, p Progress, actor string, judge *JudgeRef) {
	p.At = Now()
	a.Progress = append(a.Progress, p)
	a.report(p, actor)
	if judge != nil {
		a.Events = append(a.Events, Event{ID: UID("event-"), Type: "judge", At: p.At, SessionID: judge.ID, SessionFile: judge.File, Tool: "mission", Summary: "verdict row " + p.ID})
	}
	a.Updated = p.At
	if s.Status == StatusStopped || s.Status == StatusParked {
		return
	}
	s.Status = StatusRunning
	if p.Status.Stuck() {
		s.Status = StatusWaiting
	}
}

func (s *State) RecordHook(a *Attempt, ev Event, finger string) (bool, error) {
	for _, old := range a.Events {
		if old.ID == ev.ID {
			if old.Fingerprint != finger {
				return false, Problem("event_conflict", "event id reused with different content")
			}
			return false, nil
		}
	}
	if len(a.Events) >= eventLimit {
		return false, Problem("event_limit", "attempt event limit reached")
	}
	if ev.Type == "process-start" || ev.Type == "process-exit" {
		return false, Problem("reserved_event", "process events are reserved for the run wrapper")
	}
	if ev.SessionID != "" {
		if a.SessionID != "" && a.SessionID != ev.SessionID {
			return false, Problem("session_mismatch", "event session does not match claimed session")
		}
		a.SessionID = ev.SessionID
	}
	if a.Execution == "pi" && ev.Type == "session-start" {
		if s.Runtime == nil || s.Runtime.Workspace != ev.Workspace || ev.Pane == "" {
			return false, Problem("workspace_mismatch", "restore the Pi owner in the repository workspace")
		}
		s.Runtime.Pane = ev.Pane
	}
	if ev.SessionFile != "" {
		a.SessionFile = ev.SessionFile
	}
	ev.At = Now()
	ev.Fingerprint = finger
	a.Events = append(a.Events, ev)
	a.Updated = ev.At
	if s.Status != StatusStopped && s.Status != StatusParked && s.Holds(*a) && (ev.Type == "question" || ev.Type == "session-end" && a.Execution == "pi") {
		s.Status = StatusWaiting
	}
	return true, nil
}

func (a *Attempt) RecordBriefing() {
	a.Briefing = true
	a.ArtifactHash = ""
	a.event("briefing-recorded", a.Artifact)
}

func (a *Attempt) RecordEvidence(note string, evidence []string) {
	a.Events = append(a.Events, Event{ID: UID("event-"), Type: "evidence", At: Now(), Tool: "mission", Summary: strings.TrimSpace(note + "\nevidence: " + strings.Join(evidence, " "))})
}

func (a *Attempt) RecordPost(id, author, text, verdict, finger string, evidence []Evidence) {
	now := Now()
	count := 0
	add := func(kind, summary, verdict string) {
		eventID := id
		if count > 0 {
			eventID += "/" + strconv.Itoa(count)
		}
		a.Events = append(a.Events, Event{ID: eventID, Type: kind, At: now, Tool: "mission", Actor: author, Summary: summary, Verdict: verdict, Fingerprint: finger})
		count++
	}
	for _, ev := range evidence {
		found := false
		for i, old := range a.Evidence {
			if old.Path == ev.Path {
				a.Evidence[i], found = ev, true
				break
			}
		}
		if !found {
			a.Evidence = append(a.Evidence, ev)
		}
		add("evidence", ev.Path+" sha256="+ev.Hash, "")
	}
	if verdict != "" {
		add("verdict", text, verdict)
	}
	a.Updated = now
}

func (a *Attempt) RecordAnswer(id, author, text, finger, decision, through string) {
	now := Now()
	a.Events = append(a.Events, Event{ID: id, Type: "decision", At: now, Tool: "mission", Actor: author, Summary: text, Fingerprint: finger, Decision: decision, Through: through})
	a.Updated = now
}

func (s State) Replayed(eventID, run, finger string) (found, conflict bool) {
	for _, attempt := range s.Attempts {
		for _, old := range attempt.Events {
			if old.ID == eventID {
				return true, attempt.ID != run || old.Fingerprint != finger
			}
		}
	}
	return false, false
}

func (a *Attempt) ProcessStarted(pid int, program string) {
	a.PID, a.ProcessExited, a.ExitCode = pid, false, 0
	a.event("process-start", fmt.Sprintf("Tracked process %d started: %s", pid, program))
}

func (a *Attempt) Exited(code int) {
	a.ProcessExited, a.ExitCode = true, code
	a.event("process-exit", fmt.Sprintf("Wait observed exit %d", code))
}

func (a *Attempt) AdoptProcess(pid int) { a.PID = pid }

func (a Attempt) RunModel() string {
	if a.Model != "" || a.Definition == nil {
		return a.Model
	}
	return a.Definition.Labels["model"]
}

func (r Record) PreviousRun(current Attempt) *Attempt {
	for i := len(r.State.Attempts) - 1; i >= 0; i-- {
		a := r.State.Attempts[i]
		if a.ID != current.ID && a.Step == current.Step && a.Sequence < current.Sequence {
			return &a
		}
	}
	return nil
}

func (a *Attempt) UseSession(id, file string) { a.SessionID, a.SessionFile = id, file }

func (a *Attempt) Seated(seat *Seat) { a.Seat = seat }

func (a *Attempt) MovedTo(cwd string) { a.Cwd = cwd }

func (a *Attempt) ArtifactWritten(hash string) { a.ArtifactHash = hash }

func (a *Attempt) TranscriptSaved(rel string) { a.Transcript = rel }

func (a *Attempt) RecordVersion(version string) {
	a.Events = append(a.Events, Event{ID: UID("event-"), Type: "version", At: Now(), Tool: "mission", Summary: version})
}

func (a *Attempt) AttachHarness(harness, session, file string, pid int, seat *Seat) {
	a.Harness, a.SessionID = harness, session
	if file != "" {
		a.SessionFile = file
	}
	if pid > 0 {
		a.AdoptProcess(pid)
	}
	if seat != nil {
		a.Seat = seat
	}
}

func (a *Attempt) AttachPi(p PiAttachment, branch string) {
	a.Execution, a.Harness, a.SessionID, a.SessionFile = "pi", "pi", p.SessionID, p.SessionFile
	if a.Branch == "" {
		a.Branch = branch
	}
}

func (a *Attempt) Stop(note string) {
	at := Now()
	a.Status, a.Updated = AttemptStopped, at
	a.Events = append(a.Events, Event{ID: UID("event-"), Type: "run-stopped", At: at, Summary: note})
}

func (a *Attempt) Resume() {
	at := Now()
	a.Status, a.Updated = AttemptRunning, at
	a.Events = append(a.Events, Event{ID: UID("event-"), Type: "run-resumed", At: at, Summary: "the general resumed the mission"})
}

func NewVerification(runner string, st Step, subject string) Verification {
	v := Verification{ID: UID("verify-"), Started: Now(), Runner: runner, SubjectHash: subject, DefinitionHash: DefinitionHash(st)}
	for _, name := range StepChecks(st) {
		v.Results = append(v.Results, CheckResult{Check: name, Version: "1", Verdict: VerdictNotRun, At: v.Started, Summary: "Check has not run"})
	}
	return v
}

func (a *Attempt) BeginVerification(v Verification) {
	a.Verifying = v.ID
	a.Verifications = append(a.Verifications, v)
}

func (v *Verification) InputChanged() {
	for i := range v.Results {
		if v.Results[i].Verdict == VerdictPassed {
			v.Results[i].Verdict = VerdictInconclusive
			v.Results[i].Summary = "Checked input changed during verification; rerun checks"
		}
	}
}

func (v *Verification) Execute(checker Checker, cwd string, before Snapshot) [][]byte {
	logs := make([][]byte, len(v.Results))
	blocked := false
	for i := range v.Results {
		res := &v.Results[i]
		res.At = Now()
		if blocked {
			res.Summary = BlockedSummary
			continue
		}
		name, advisory := Advisory(res.Check)
		started := time.Now()
		if verdict, summary, ok := PureCheck(name, before); ok {
			res.Verdict, res.Summary = verdict, summary
		} else if out, log, e := checker.Run(name, cwd, before); e != nil {
			res.Verdict, res.Summary = VerdictInconclusive, e.Error()
		} else {
			res.Verdict, res.Summary, logs[i] = out.Verdict, out.Summary, log
		}
		res.Duration = max(time.Millisecond, time.Since(started).Round(time.Millisecond))
		if Blocks(res.Verdict) && !advisory {
			blocked = true
		}
	}
	return logs
}

func (c *CheckResult) Attest(evidence ...Evidence) { c.Evidence = evidence }

func (a *Attempt) EndVerification(v *Verification) {
	v.Ended = Now()
	for i := range a.Verifications {
		if a.Verifications[i].ID == v.ID {
			a.Verifications[i] = *v
		}
	}
	a.Verifying = ""
	a.Updated = Now()
	a.event("checks-completed", VerificationSummary(*v))
}
