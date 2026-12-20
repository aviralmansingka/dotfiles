package missions

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/domain/mission"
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
		if r.State.Status == ClosedStatus {
			continue
		}
		st, e := mission.NextStep(r.Mission, r.State)
		if e != nil {
			continue
		}
		rr, e := s.Repos.Repo(r.Mission.Repo)
		if e != nil {
			return nil, e
		}
		out = append(out, mission.Work{Handle: r.Handle, Title: r.Mission.Title, Step: st, Goal: r.Mission.Goal, Cwd: rr.Bindings[s.Host.Machine()]})
	}
	return out, nil
}

type RunSpec struct {
	Actor, Harness, Model, SessionID, SessionFile, Cwd string
	Seat                                               *mission.Seat
	Take                                               bool
	Pi                                                 *mission.PiAttachment
}

const (
	ClaimLive     = "live"
	claimStale    = "stale"
	ClaimUnknown  = "unknown"
	ClaimReleased = "released"
	takenOver     = "taken_over"
)

var LiveWindow = 2 * time.Minute

type claimView struct {
	State       string `json:"state"`
	HeartbeatAt string `json:"heartbeat_at,omitempty"`
	Since       string `json:"since,omitempty"`
}

func (s *App) claimOf(a mission.Attempt) (claimView, error) {
	if !mission.Active(a) {
		return claimView{State: ClaimReleased, HeartbeatAt: a.HeartbeatAt}, nil
	}
	beat, ok, e := s.Beats.LastBeat(a.ID)
	if e != nil {
		ok = false
	}
	v := claimView{State: ClaimUnknown}
	if ok {
		v.HeartbeatAt = beat.UTC().Format(time.RFC3339Nano)
		v.State, v.Since = claimStale, time.Since(beat).Round(time.Second).String()
	}
	if ok && time.Since(beat) < LiveWindow || a.Machine == s.Host.Machine() && processLiveness(a) == processLive {
		v.State, v.Since = ClaimLive, ""
	}
	return v, e
}

func holderLine(h string, a mission.Attempt, v claimView) string {
	who := cmp.Or(a.Agent, "unknown")
	if a.Harness != "" {
		who += " via " + a.Harness
	}
	return fmt.Sprintf("%s is held by run %s (%s on %s, claim %s); see it with:\n  mission open %s %s", a.Step, a.ID, who, a.Machine, v.State, h, a.Step)
}

func (s *App) Claim(h, stepID string, rs RunSpec) (mission.Claim, error) {
	var claim mission.Claim
	if rs.Actor == "" {
		return claim, mission.Problem("agent_required", "--agent names who holds the claim")
	}
	if e := s.rebaseline(h); e != nil {
		return claim, e
	}
	if r, e := s.Load(h); e == nil && rs.Cwd == "" && r.State.Runtime == nil && r.Mission.Kind == "implementation" {
		if _, e := s.Workspace(h, "", "", ""); e != nil {
			return claim, e
		}
	}
	_, e := s.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		if e := claimable(*r); e != nil {
			return e
		}
		previous := ""
		if r.State.Active != "" {
			a, e := mission.FindAttempt(&r.State, r.State.Active)
			if e != nil {
				return e
			}
			v, e := s.claimOf(*a)
			if e != nil {
				s.ledgerBusLog(*r, a.ID, e)
			}
			switch {
			case stepID != "" && stepID != a.Step:
				return mission.Problem("busy", "%s", holderLine(r.Handle, *a, v))
			case v.State == ClaimLive:
				return mission.Problem("claim_held", "%s", holderLine(r.Handle, *a, v))
			case v.State == ClaimUnknown && !rs.Take:
				return mission.Problem("claim_unknown", "%s\nIt never sent a heartbeat; take it over with --take", holderLine(r.Handle, *a, v))
			}
			r.State.TakeOver(a, fmt.Sprintf("claim %s, taken over by %s", v.State, rs.Actor), s.heartbeat(*r, a.ID))
			previous = a.ID
		}
		st, e := mission.NextStep(r.Mission, r.State)
		if e != nil {
			return e
		}
		if stepID != "" && stepID != st.ID {
			if _, e := r.Mission.StepIndex(stepID); e != nil {
				return e
			}
			return mission.Problem("step_blocked", "%s is not ready; the next step is %s", stepID, st.ID)
		}
		if st.Agent != "any" && rs.Actor != st.Agent {
			return mission.Problem("agent_mismatch", "%s expects agent %s", st.ID, st.Agent)
		}
		if e := s.briefCurrent(*r); e != nil {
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
		cwd, e = s.checkoutDir(repo, cwd)
		if e != nil {
			return e
		}
		branch := ""
		if r.State.Runtime != nil && r.State.Runtime.Machine != s.Host.Machine() {
			return mission.Problem("wrong_machine", "mission worktree is bound on %s", r.State.Runtime.Machine)
		}
		all, e := s.list()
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
			if e := s.attachBinding(r, *rs.Pi, cwd, branch); e != nil {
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
		started, e := s.startAttempt(r, st, a)
		if e != nil {
			return e
		}
		if previous != "" {
			r.State.HandOver(previous, started.ID)
		}
		claim, e = s.emitClaim(*r, *started)
		if e != nil {
			return e
		}
		claim.Environment["MISSION_BIN"] = s.Exe
		return nil
	})
	return claim, e
}

func (s *App) heartbeat(r mission.Record, run string) string {
	beat, ok, e := s.Beats.LastBeat(run)
	if e != nil {
		s.ledgerBusLog(r, run, e)
		return ""
	}
	if !ok {
		return ""
	}
	return beat.UTC().Format(time.RFC3339Nano)
}

func (s *App) activeHeartbeat(r mission.Record) string {
	if r.State.Active == "" {
		return ""
	}
	return s.heartbeat(r, r.State.Active)
}

func claimable(r mission.Record) error {
	if n := os.Getenv("MISSION_SORTIE"); n != "" && n != strconv.Itoa(r.State.Sortie) {
		return mission.Problem("sortie_ended", "sortie %s of %s has ended; the mission is on sortie %d", n, r.Handle, r.State.Sortie)
	}
	return r.Claimable()
}

func (s *App) Beat(h, run string) error {
	r, e := s.Load(h)
	if e != nil {
		return e
	}
	if _, e = r.State.HeldRun(run); e != nil {
		return e
	}
	if e := s.Beats.Beat(run, time.Now()); e != nil {
		s.ledgerBusLog(r, run, e)
	}
	return nil
}

func (s *App) Release(h, stepID, run, note string) (mission.Record, error) {
	return s.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		a, e := r.ClaimedRun(stepID, run)
		if e != nil {
			return e
		}
		r.State.Release(a, cmp.Or(trimNote(note), "released"), s.heartbeat(*r, a.ID))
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
	app.Writer += ": brief re-baselined"
	_, e := app.updateProjected(h, false, func(r *mission.Record) error {
		if !r.Rebaseline() {
			return mission.ErrNoWrite
		}
		return nil
	})
	return e
}

func (s *App) checkoutDir(repo mission.Repo, cwd string) (string, error) {
	if cwd == "" {
		cwd = repo.Bindings[s.Host.Machine()]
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

func (s *App) startAttempt(r *mission.Record, st mission.Step, draft mission.Attempt) (*mission.Attempt, error) {
	a, e := r.DraftAttempt(st, draft, s.Host.Machine())
	if e != nil {
		return nil, e
	}
	if _, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact); e != nil {
		return nil, e
	}
	if a.Branch, e = s.prepareStepBranch(r, a, st.ID); e != nil {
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

func trimNote(note string) string {
	n := []rune(strings.TrimSpace(note))
	if len(n) > 2000 {
		n = append(n[:1999], '…')
	}
	return string(n)
}
