package claims

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/git"
	"mission.local/prototype/internal/ports/missions"
)

type RunSpec struct {
	Actor, Harness, Model, SessionID, SessionFile, Cwd string
	Seat                                               *mission.Seat
	Take                                               bool
	Pi                                                 *mission.PiAttachment
}

const (
	ClaimLive     = "live"
	ClaimStale    = "stale"
	ClaimUnknown  = "unknown"
	ClaimReleased = "released"
)

type Claims struct {
	Ledger    *ledger.Ledger
	Worktree  *Worktree
	Repos     missions.Registry
	Checkouts git.Checkouts
	Beats     bus.Heartbeats
	Host      git.Host
	Files     artifacts.Files
	Sessions  Sessions
	Exe       string
	Version   func() string
}

type ClaimView struct {
	State       string `json:"state"`
	HeartbeatAt string `json:"heartbeat_at,omitempty"`
	Since       string `json:"since,omitempty"`
}

func (s *Claims) ClaimOf(a mission.Attempt) (ClaimView, error) {
	if !mission.Active(a) {
		return ClaimView{State: ClaimReleased, HeartbeatAt: a.HeartbeatAt}, nil
	}
	beat, ok, e := s.Beats.LastBeat(a.ID)
	if e != nil {
		ok = false
	}
	v := ClaimView{State: ClaimUnknown}
	if ok {
		v.HeartbeatAt = beat.UTC().Format(time.RFC3339Nano)
		v.State, v.Since = ClaimStale, time.Since(beat).Round(time.Second).String()
	}
	if ok && time.Since(beat) < ledger.LiveWindow || a.Machine == s.Host.Machine() && ProcessLive(a) {
		v.State, v.Since = ClaimLive, ""
	}
	return v, e
}

func HolderLine(h string, a mission.Attempt, v ClaimView) string {
	who := cmp.Or(a.Agent, "unknown")
	if a.Harness != "" {
		who += " via " + a.Harness
	}
	return fmt.Sprintf("%s is held by run %s (%s on %s, claim %s); see it with:\n  mission open %s %s", a.Step, a.ID, who, a.Machine, v.State, h, a.Step)
}

func (s *Claims) Claim(h, stepID string, rs RunSpec) (mission.Claim, error) {
	var claim mission.Claim
	if rs.Actor == "" {
		return claim, mission.Problem("agent_required", "--agent names who holds the claim")
	}
	if e := s.Ledger.Rebaseline(h); e != nil {
		return claim, e
	}
	if r, e := s.Ledger.Load(h); e == nil && rs.Cwd == "" && r.State.Runtime == nil && r.Mission.Kind == "implementation" {
		if _, e := s.Worktree.Workspace(h, "", "", ""); e != nil {
			return claim, e
		}
	}
	_, e := s.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		if e := Claimable(*r); e != nil {
			return e
		}
		previous := ""
		ready := mission.ReadySteps(r.Mission, r.State)
		if a := r.State.Claim(stepID); a != nil && (stepID != "" || len(ready) == 0) {
			v, e := s.ClaimOf(*a)
			if e != nil {
				s.Ledger.Log(*r, a.ID, e)
			}
			switch {
			case v.State == ClaimLive:
				return mission.Problem("claim_held", "%s", HolderLine(r.Handle, *a, v))
			case v.State == ClaimUnknown && !rs.Take:
				return mission.Problem("claim_unknown", "%s\nIt never sent a heartbeat; take it over with --take", HolderLine(r.Handle, *a, v))
			}
			r.State.TakeOver(a, fmt.Sprintf("claim %s, taken over by %s", v.State, rs.Actor), s.Heartbeat(*r, a.ID))
			previous, stepID = a.ID, a.Step
		}
		st, e := s.claimed(*r, stepID)
		if e != nil {
			return e
		}
		if st.Agent != "any" && rs.Actor != st.Agent {
			return mission.Problem("agent_mismatch", "%s expects agent %s", st.ID, st.Agent)
		}
		if e := BriefCurrent(*r); e != nil {
			return e
		}
		repo, e := s.Repos.Repo(r.Mission.Repo)
		if e != nil {
			return e
		}
		cwd := rs.Cwd
		if cwd == "" && r.State.Runtime != nil {
			cwd = r.State.Runtime.Cwd
		}
		cwd, e = s.Worktree.CheckoutDir(repo, cwd)
		if e != nil {
			return e
		}
		branch := ""
		if r.State.Runtime != nil && r.State.Runtime.Machine != s.Host.Machine() {
			return mission.Problem("wrong_machine", "mission worktree is bound on %s", r.State.Runtime.Machine)
		}
		all, e := s.Ledger.List()
		if e != nil {
			return e
		}
		for _, other := range all {
			if other.Handle != h && other.State.Runtime != nil && other.State.Runtime.Machine == s.Host.Machine() && other.State.Runtime.Cwd == cwd {
				return mission.Problem("worktree_busy", "worktree belongs to mission %s", other.Handle)
			}
		}
		if r.State.Runtime != nil && r.State.Runtime.Cwd != cwd {
			return mission.Problem("worktree_mismatch", "mission is bound to %s", r.State.Runtime.Cwd)
		}
		if r.Mission.Kind == "implementation" || rs.Pi != nil {
			binding := repo.Bindings[s.Host.Machine()]
			a, e := s.Checkouts.Common(binding)
			if e != nil {
				return e
			}
			b, e := s.Checkouts.Common(cwd)
			if e != nil || a != b {
				return mission.Problem("wrong_repository", "writer cwd must belong to the registered repository")
			}
			branch, e = s.Checkouts.Branch(cwd)
			if e != nil {
				return e
			}
			if branch == "" || branch == "main" || branch == "master" {
				return mission.Problem("isolated_worktree_required", "writer missions require an existing non-main worktree")
			}
			root, gitDir, e := s.Checkouts.Checkout(cwd)
			if e != nil {
				return e
			}
			if gitDir == b {
				return mission.Problem("isolated_worktree_required", "use a linked worktree; the primary checkout is reserved")
			}
			cwd = root
			for _, other := range all {
				if other.Handle == h {
					continue
				}
				if other.State.Runtime != nil && other.State.Runtime.Cwd == cwd {
					return mission.Problem("worktree_busy", "worktree belongs to mission %s", other.Handle)
				}
				for _, aa := range other.State.Attempts {
					if mission.Active(aa) && aa.Cwd == cwd {
						return mission.Problem("worktree_busy", "worktree already held by run %s", aa.ID)
					}
				}
			}
		}
		if rs.Model == st.Labels["model"] {
			rs.Model = ""
		}
		a := mission.Attempt{Agent: rs.Actor, Harness: rs.Harness, Model: rs.Model, SessionID: rs.SessionID, SessionFile: rs.SessionFile, Seat: rs.Seat, Cwd: cwd, Branch: branch}
		if rs.Pi != nil {
			if e := s.Worktree.Bind(r, *rs.Pi, cwd, branch); e != nil {
				return e
			}
			a.Execution = "pi"
		} else if r.Mission.Kind == "implementation" && r.State.Runtime == nil {
			common, e := s.Checkouts.Common(cwd)
			if e != nil {
				return e
			}
			r.State.Bind(mission.RuntimeBinding{Machine: s.Host.Machine(), Cwd: cwd, Branch: branch, Common: common})
		}
		started, e := s.StartAttempt(r, st, a)
		if e != nil {
			return e
		}
		if previous != "" {
			r.State.HandOver(previous, started.ID)
		}
		claim, e = s.EmitClaim(*r, *started)
		if e != nil {
			return e
		}
		claim.Environment["MISSION_BIN"] = s.Exe
		return nil
	})
	return claim, e
}

func (s *Claims) claimed(r mission.Record, stepID string) (mission.Step, error) {
	if stepID == "" {
		return mission.NextStep(r.Mission, r.State)
	}
	i, e := r.Mission.StepIndex(stepID)
	if e != nil {
		return mission.Step{}, e
	}
	if mission.Ready(r.Mission, r.State, stepID) {
		return r.Mission.Steps[i], nil
	}
	for _, need := range r.Mission.Unmet(r.State, stepID) {
		if a := r.State.Claim(need); a != nil {
			v, _ := s.ClaimOf(*a)
			return mission.Step{}, mission.Problem("busy", "%s", HolderLine(r.Handle, *a, v))
		}
	}
	next, e := mission.NextStep(r.Mission, r.State)
	if e != nil {
		return mission.Step{}, e
	}
	return mission.Step{}, mission.Problem("step_blocked", "%s is not ready; the next step is %s", stepID, next.ID)
}

func (s *Claims) Heartbeat(r mission.Record, run string) string {
	beat, ok, e := s.Beats.LastBeat(run)
	if e != nil {
		s.Ledger.Log(r, run, e)
		return ""
	}
	if !ok {
		return ""
	}
	return beat.UTC().Format(time.RFC3339Nano)
}

func Claimable(r mission.Record) error {
	if n := os.Getenv("MISSION_SORTIE"); n != "" && n != strconv.Itoa(r.State.Sortie) {
		return mission.Problem("sortie_ended", "sortie %s of %s has ended; the mission is on sortie %d", n, r.Handle, r.State.Sortie)
	}
	return r.Claimable()
}

func (s *Claims) Beat(h, run string) error {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return e
	}
	if _, e = r.State.HeldRun(run); e != nil {
		return e
	}
	if e := s.Beats.Beat(run, time.Now()); e != nil {
		s.Ledger.Log(r, run, e)
	}
	return nil
}

func (s *Claims) Release(h, stepID, run, note string) (mission.Record, error) {
	return s.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		a, e := r.ClaimedRun(stepID, run)
		if e != nil {
			return e
		}
		r.State.Release(a, cmp.Or(ledger.TrimNote(note), "released"), s.Heartbeat(*r, a.ID))
		return nil
	})
}

func BriefCurrent(r mission.Record) error {
	if r.DefinitionHash != r.State.SpecHash {
		return mission.Problem("brief_changed", "mission brief changed; explicit reconciliation required")
	}
	return nil
}

func (s *Claims) StartAttempt(r *mission.Record, st mission.Step, draft mission.Attempt) (*mission.Attempt, error) {
	a, e := r.DraftAttempt(st, draft, s.Host.Machine())
	if e != nil {
		return nil, e
	}
	if _, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact); e != nil {
		return nil, e
	}
	if a.Branch, e = s.Worktree.CutStep(r, a, st.ID); e != nil {
		return nil, e
	}
	return r.StartAttempt(st, a, s.Version()), nil
}

func processLiveness(a mission.Attempt) liveness {
	host, _ := os.Hostname()
	if a.PID <= 0 || a.Machine != host {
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

func ProcessLive(a mission.Attempt) bool { return processLiveness(a) == processLive }
