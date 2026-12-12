package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func (s *App) ready(repo string) ([]mission.Work, error) {
	recs, e := s.list()
	if e != nil {
		return nil, e
	}
	out := []mission.Work{}
	for _, r := range recs {
		if repo != "" && r.Mission.Repo != repo {
			continue
		}
		if r.State.Status == closedStatus {
			continue
		}
		ready := mission.Ready(r.Mission, r.State)
		if len(ready) == 0 {
			continue
		}
		rr, e := s.Repo.Repo(r.Mission.Repo)
		if e != nil {
			return nil, e
		}
		for _, st := range r.Mission.Steps {
			if ready[st.ID] {
				out = append(out, mission.Work{Handle: r.Handle, Title: r.Mission.Title, Step: st, Goal: r.Mission.Goal, Cwd: rr.Bindings[s.Catalog.Machine()]})
			}
		}
	}
	return out, nil
}

type runSpec struct {
	Actor, Harness, Model, SessionID, SessionFile, Cwd string
	Seat                                               *mission.Seat
	Take, Ready                                        bool
	Pi                                                 *mission.PiAttachment
}

const (
	claimLive     = "live"
	claimStale    = "stale"
	claimUnknown  = "unknown"
	claimReleased = "released"
	takenOver     = "taken_over"
)

var liveWindow = 2 * time.Minute

type claimView struct {
	State       string `json:"state"`
	HeartbeatAt string `json:"heartbeat_at,omitempty"`
	Since       string `json:"since,omitempty"`
}

func (s *App) claimOf(a mission.Attempt) (claimView, error) {
	if !mission.Active(a) {
		return claimView{State: claimReleased, HeartbeatAt: a.HeartbeatAt}, nil
	}
	beat, ok, e := s.Beats.LastBeat(a.ID)
	if e != nil {
		ok = false
	}
	v := claimView{State: claimUnknown}
	if ok {
		v.HeartbeatAt = beat.UTC().Format(time.RFC3339Nano)
		v.State, v.Since = claimStale, time.Since(beat).Round(time.Second).String()
	}
	if ok && time.Since(beat) < liveWindow || a.Machine == s.Catalog.Machine() && processLiveness(a) == processLive {
		v.State, v.Since = claimLive, ""
	}
	return v, e
}

func holderLine(h string, a mission.Attempt, v claimView) string {
	who := platform.Fallback(a.Agent, "unknown")
	if a.Harness != "" {
		who += " via " + a.Harness
	}
	return fmt.Sprintf("%s is held by run %s (%s on %s, claim %s); see it with:\n  mission open %s %s", a.Step, a.ID, who, a.Machine, v.State, h, a.Step)
}

func (s *App) claim(h, stepID string, rs runSpec) (mission.Claim, error) {
	var claim mission.Claim
	if rs.Actor == "" {
		return claim, mission.Problem("agent_required", "--agent names who holds the claim")
	}
	if e := s.rebaseline(h); e != nil {
		return claim, e
	}
	if r, e := s.load(h); e == nil && rs.Cwd == "" && r.State.Runtime == nil && r.Mission.Kind == "implementation" {
		if _, e := s.workspace(h, "", "", ""); e != nil {
			return claim, e
		}
	}
	_, e := s.update(h, func(r *mission.Record) error {
		if rs.Ready && r.State.Status == mission.StatusSucceeded {
			return mission.Problem("complete", "all mission steps and checkpoints are complete")
		}
		if e := requireOpen(*r); e != nil {
			return e
		}
		if e := claimable(*r); e != nil {
			return e
		}
		previous := -1
		if a := r.State.Claim(stepID); a != nil && !rs.Ready {
			stepID = a.Step
			v, e := s.claimOf(*a)
			if e != nil {
				s.ledgerBusLog(*r, a.ID, e)
			}
			switch {
			case v.State == claimLive:
				return mission.Problem("claim_held", "%s", holderLine(r.Handle, *a, v))
			case v.State == claimUnknown && !rs.Take:
				return mission.Problem("claim_unknown", "%s\nIt never sent a heartbeat; take it over with --take", holderLine(r.Handle, *a, v))
			}
			s.endRun(r, a, takenOver, fmt.Sprintf("claim %s, taken over by %s", v.State, rs.Actor))
			returnStep(r, a)
			for i := range r.State.Attempts {
				if r.State.Attempts[i].ID == a.ID {
					previous = i
				}
			}
		}
		st, e := mission.NextStep(r.Mission, r.State)
		if e != nil {
			return e
		}
		if stepID != "" && stepID != st.ID {
			i, e := stepIndex(r.Mission, stepID)
			if e != nil {
				return e
			}
			if !mission.Ready(r.Mission, r.State)[stepID] {
				return mission.Problem("step_blocked", "%s is not ready; the next step is %s", stepID, st.ID)
			}
			st = r.Mission.Steps[i]
		}
		if st.Agent != "any" && rs.Actor != st.Agent {
			return mission.Problem("agent_mismatch", "%s expects agent %s", st.ID, st.Agent)
		}
		if e := s.briefCurrent(*r); e != nil {
			return e
		}
		repo, e := s.Repo.Repo(r.Mission.Repo)
		if e != nil {
			return e
		}
		cwd := rs.Cwd
		if cwd == "" && r.State.Runtime != nil {
			cwd = r.State.Runtime.Cwd
		}
		cwd, e = s.checkoutDir(repo, cwd)
		if e != nil {
			return e
		}
		branch := ""
		if r.State.Runtime != nil && r.State.Runtime.Machine != s.Catalog.Machine() {
			return mission.Problem("wrong_machine", "mission worktree is bound on %s", r.State.Runtime.Machine)
		}
		if r.Mission.Kind == "implementation" || rs.Pi != nil {
			cwd, _, e = s.Catalog.Checkout(cwd)
			if e != nil {
				return e
			}
			branch, e = s.Catalog.Branch(cwd)
			if e != nil {
				return e
			}
			if _, e = s.checkBinding(*r, cwd, branch); e != nil {
				return e
			}
		} else if b := r.State.Runtime; b != nil && b.Cwd != cwd {
			return mission.Problem("worktree_mismatch", "mission is bound to %s", b.Cwd)
		} else if e = s.checkAvailable(h, cwd, false); e != nil {
			return e
		}
		if rs.Model == st.Labels["model"] {
			rs.Model = ""
		}
		a := mission.Attempt{Agent: rs.Actor, Harness: rs.Harness, Model: rs.Model, SessionID: rs.SessionID, SessionFile: rs.SessionFile, Seat: rs.Seat, Cwd: cwd, Branch: branch}
		if rs.Pi != nil {
			if e := s.attachBinding(r, *rs.Pi, cwd, branch); e != nil {
				return e
			}
			a.Execution = "pi"
		} else if r.Mission.Kind == "implementation" && r.State.Runtime == nil {
			common, e := s.Catalog.Common(cwd)
			if e != nil {
				return e
			}
			r.State.Runtime = &mission.RuntimeBinding{Machine: s.Catalog.Machine(), Cwd: cwd, Branch: branch, Common: common}
		}
		started, e := s.startAttempt(r, st, a)
		if e != nil {
			return e
		}
		if previous >= 0 {
			old := &r.State.Attempts[previous]
			old.TakenOverBy = started.ID
		}
		claim, e = s.emitClaim(*r, *started)
		if e != nil {
			return e
		}
		exe, _ := os.Executable()
		claim.Environment["MISSION_BIN"] = exe
		return nil
	})
	return claim, e
}

func (s *App) endRun(r *mission.Record, a *mission.Attempt, status, note string) {
	at := mission.Now()
	if beat, ok, e := s.Beats.LastBeat(a.ID); e != nil {
		s.ledgerBusLog(*r, a.ID, e)
	} else if ok {
		a.HeartbeatAt = beat.UTC().Format(time.RFC3339Nano)
	}
	a.Status, a.Ended, a.Updated = status, at, at
	a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "run-" + strings.ReplaceAll(status, "_", "-"), At: at, Summary: note})
	if r.State.Active == a.ID {
		r.State.Active = ""
		for i := len(r.State.Attempts) - 1; i >= 0; i-- {
			if other := r.State.Attempts[i]; r.State.Holds(other) {
				r.State.Active, r.State.Current = other.ID, other.Step
				return
			}
		}
		if r.State.Sortie == 0 {
			r.State.Status = mission.StatusReady
		}
	}
}

func returnStep(r *mission.Record, a *mission.Attempt) {
	ss := r.State.Steps[a.Step]
	if ss.Status != "needs_changes" {
		ss.Status = "pending"
	}
	ss.Attempt = a.ID
	r.State.Steps[a.Step] = ss
}

func claimable(r mission.Record) error {
	if n := os.Getenv("MISSION_SORTIE"); n != "" && n != strconv.Itoa(r.State.Sortie) {
		return mission.Problem("sortie_ended", "sortie %s of %s has ended; the mission is on sortie %d", n, r.Handle, r.State.Sortie)
	}
	switch r.State.Status {
	case mission.StatusStopped:
		return mission.Problem("mission_stopped", "%s is stopped; the general resumes it with mission resume %s", r.Handle, r.Handle)
	case mission.StatusRetrying, mission.StatusFailed:
		return mission.Problem("invalid_move", "%s is %s; no step can be claimed", r.Handle, r.State.Status)
	}
	return nil
}

func runFor(r *mission.Record, run string) (*mission.Attempt, error) {
	a, e := mission.FindAttempt(&r.State, run)
	if e != nil {
		return nil, e
	}
	if r.State.Holds(*a) {
		return a, nil
	}
	if a.TakenOverBy != "" {
		return a, mission.Problem("claim_lost", "run %s lost its claim on %s to run %s; stop working on it", a.ID, a.Step, a.TakenOverBy)
	}
	return a, mission.Problem("claim_lost", "run %s no longer holds %s (it is %s); stop working on it", a.ID, a.Step, a.Status)
}

func heldRun(r *mission.Record, stepID, run string) (*mission.Attempt, error) {
	if run != "" {
		a, e := runFor(r, run)
		if e == nil && stepID != "" && a.Step != stepID {
			return a, mission.Problem("claim_lost", "run %s holds %s, not %s", a.ID, a.Step, stepID)
		}
		return a, e
	}
	a := r.State.Claim(stepID)
	if a == nil {
		return nil, mission.Problem("not_claimed", "%s has no claim to end", platform.Fallback(stepID, r.Handle))
	}
	if stepID == "" {
		for _, other := range r.State.Attempts {
			if other.ID != a.ID && r.State.Holds(other) {
				return nil, mission.Problem("usage", "name the step or run; %s has multiple claims", r.Handle)
			}
		}
	}
	return a, nil
}

func (s *App) beat(h, run string) error {
	r, e := s.load(h)
	if e != nil {
		return e
	}
	if _, e = runFor(&r, run); e != nil {
		return e
	}
	if e := s.Beats.Beat(run, time.Now()); e != nil {
		s.ledgerBusLog(r, run, e)
	}
	return nil
}

func (s *App) release(h, stepID, run, note string) (mission.Record, error) {
	return s.update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		a, e := heldRun(r, stepID, run)
		if e != nil {
			return e
		}
		s.endRun(r, a, claimReleased, platform.Fallback(trimNote(note), "released"))
		returnStep(r, a)
		return nil
	})
}

func (s *App) briefCurrent(r mission.Record) error {
	if r.DefinitionHash != r.State.SpecHash {
		return mission.Problem("brief_changed", "mission brief changed; explicit reconciliation required")
	}
	return nil
}

func (s *App) rebaseline(h string) error {
	app := *s
	app.writer += ": brief re-baselined"
	_, e := app.updateProjected(h, false, func(r *mission.Record) error {
		if len(r.State.Attempts) > 0 || requireOpen(*r) != nil {
			return mission.ErrNoWrite
		}
		if r.DefinitionHash == r.State.SpecHash {
			return mission.ErrNoWrite
		}
		fresh := mission.StateFor(r.Mission, r.DefinitionHash)
		fresh.Ticket, fresh.Outbox = r.State.Ticket, r.State.Outbox
		fresh.Revision, fresh.Runtime, fresh.Edits = r.State.Revision, r.State.Runtime, r.State.Edits
		r.State = fresh
		return nil
	})
	return e
}

func (s *App) checkoutDir(repo mission.Repo, cwd string) (string, error) {
	if cwd == "" {
		cwd = repo.Bindings[s.Catalog.Machine()]
	}
	if cwd == "" {
		return "", mission.Problem("no_checkout", "register a checkout binding on this machine")
	}
	cwd, e := filepath.Abs(cwd)
	if e != nil {
		return "", e
	}
	return filepath.EvalSymlinks(cwd)
}

func (s *App) startAttempt(r *mission.Record, st mission.Step, a mission.Attempt) (*mission.Attempt, error) {
	ss := r.State.Steps[st.ID]
	if budget := r.Mission.AttemptBudget(st.ID); ss.Attempts >= budget {
		return nil, mission.Problem("attempts_spent", "%s has used its %d attempts this sortie", st.ID, budget)
	}
	seq := len(r.State.Attempts) + 1
	artifact := filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%03d", seq), st.Output))
	if _, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, artifact); e != nil {
		return nil, e
	}
	a.ID, a.Sequence, a.Step, a.Status, a.Sortie = mission.UID("attempt-"), seq, st.ID, "running", r.State.Sortie
	a.Started, a.Updated, a.Machine = mission.Now(), mission.Now(), s.Catalog.Machine()
	a.SpecHash, a.Artifact, a.Events = r.State.SpecHash, artifact, []mission.Event{}
	if e := s.prepareStepBranch(r, &a, st.ID); e != nil {
		return nil, e
	}
	ss = r.State.Steps[st.ID]
	a.Base = ss.Base
	a.Definition = &st
	a.Brief = assignedBrief(r.Mission, st)
	if a.RetryNote != "" {
		a.Brief += "\n## What to do differently\n\n" + a.RetryNote + "\n"
	}
	a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "version", At: mission.Now(), Tool: "mission", Summary: versionSummary(rexVersionRead())})
	r.State.Attempts = append(r.State.Attempts, a)
	r.State.Active = a.ID
	r.State.Current = st.ID
	r.State.Status = "running"
	r.State.Steps[st.ID] = mission.StepState{Status: "running", Attempt: a.ID, Attempts: ss.Attempts + 1, Base: ss.Base}
	return &r.State.Attempts[len(r.State.Attempts)-1], nil
}

func processLiveness(a mission.Attempt) liveness {
	if a.PID <= 0 || a.Machine != platform.Machine() {
		return processUninspectable
	}
	e := syscall.Kill(a.PID, 0)
	switch {
	case e == nil, errors.Is(e, syscall.EPERM):
		return processLive
	case errors.Is(e, syscall.ESRCH):
		return processGone
	}
	return processUninspectable
}

type liveness int

const (
	processGone liveness = iota
	processLive
	processUninspectable
)

func trimNote(note string) string {
	n := []rune(strings.TrimSpace(note))
	if len(n) > 2000 {
		n = append(n[:1999], '…')
	}
	return string(n)
}
