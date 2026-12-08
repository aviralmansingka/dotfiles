package main

import (
	"crypto/subtle"
	"fmt"
	"os"
	"path/filepath"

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
		// A closed mission is retired work: `/cleanup` closed its record, so it
		// never appears as ready work again.
		if r.State.Status == closedStatus {
			continue
		}
		st, e := mission.NextStep(r.Mission, r.State)
		if e != nil {
			continue
		}
		rr, e := s.Repo.Repo(r.Mission.Repo)
		if e != nil {
			return nil, e
		}
		out = append(out, mission.Work{Handle: r.Handle, Title: r.Mission.Title, Step: st, Goal: r.Mission.Goal, Cwd: rr.Bindings[s.Catalog.Machine()]})
	}
	return out, nil
}
func (s *App) claim(h, agent, session, cwd string, managed bool, pi ...*mission.PiAttachment) (mission.Claim, error) {
	var claim mission.Claim
	if agent == "" {
		return claim, mission.Problem("agent_required", "--agent identifies the claiming agent")
	}
	if e := s.rebaseline(h); e != nil {
		return claim, e
	}
	token := mission.UID("claim-")
	var attachment *mission.PiAttachment
	if len(pi) > 0 {
		attachment = pi[0]
		token = attachment.Token
	}
	r, e := s.update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		st, e := mission.NextStep(r.Mission, r.State)
		if e != nil {
			return e
		}
		if st.Agent != "any" && agent != st.Agent {
			return mission.Problem("agent_mismatch", "%s expects agent %s", st.ID, st.Agent)
		}
		idx, _ := stepIndex(r.Mission, st.ID)
		if idx > 0 {
			prev := r.State.Steps[r.Mission.Steps[idx-1].ID]
			if a, e := mission.FindAttempt(&r.State, prev.Attempt); e == nil && len(a.Verifications) > 0 && !s.verified(*r, *a) {
				return mission.Problem("evidence_changed", "previous step's checked input or evidence changed; reset and rerun that step")
			}
		}
		if e := s.briefCurrent(*r); e != nil {
			return e
		}
		repo, e := s.Repo.Repo(r.Mission.Repo)
		if e != nil {
			return e
		}
		cwd, e = s.checkoutDir(repo, cwd)
		if e != nil {
			return e
		}
		branch := ""
		if r.State.Runtime != nil && r.State.Runtime.Machine != s.Catalog.Machine() {
			return mission.Problem("wrong_machine", "mission worktree is bound on %s", r.State.Runtime.Machine)
		}
		allBindings, e := s.list()
		if e != nil {
			return e
		}
		for _, other := range allBindings {
			if other.Handle != h && other.State.Runtime != nil && other.State.Runtime.Machine == s.Catalog.Machine() && other.State.Runtime.Cwd == cwd {
				return mission.Problem("worktree_busy", "worktree belongs to mission %s", other.Handle)
			}
		}
		if r.State.Runtime != nil && r.State.Runtime.Cwd != cwd {
			return mission.Problem("worktree_mismatch", "mission is bound to %s", r.State.Runtime.Cwd)
		}
		if r.State.Runtime != nil && r.State.Runtime.SessionID != "" && (attachment == nil || r.State.Runtime.SessionID != session) {
			return mission.Problem("session_owned", "mission worktree already has a durable Pi owner")
		}
		if r.Mission.Kind == "implementation" || attachment != nil {
			if !managed {
				return mission.Problem("managed_required", "writer missions require mission run so process exit is observed")
			}
			binding := repo.Bindings[s.Catalog.Machine()]
			a, e := s.Catalog.Common(binding)
			if e != nil {
				return e
			}
			b, e := s.Catalog.Common(cwd)
			if e != nil || a != b {
				return mission.Problem("wrong_repository", "writer cwd must belong to the registered repository")
			}
			branch, e = s.Catalog.Branch(cwd)
			if e != nil {
				return e
			}
			if branch == "" || branch == "main" || branch == "master" {
				return mission.Problem("isolated_worktree_required", "writer missions require an existing non-main worktree")
			}
			root, gitDir, e := s.Catalog.Checkout(cwd)
			if e != nil {
				return e
			}
			if gitDir == b {
				return mission.Problem("isolated_worktree_required", "use a linked worktree; the primary checkout is reserved")
			}
			cwd = root
			all, e := s.list()
			if e != nil {
				return e
			}
			for _, other := range all {
				if other.Handle != h && other.State.Runtime != nil && other.State.Runtime.Cwd == cwd {
					return mission.Problem("worktree_busy", "worktree belongs to mission %s", other.Handle)
				}
				for _, aa := range other.State.Attempts {
					if mission.Active(aa) && aa.Cwd == cwd {
						return mission.Problem("worktree_busy", "worktree already owned by active attempt %s", aa.ID)
					}
				}
			}
		}
		a := mission.Attempt{Agent: agent, SessionID: session, Cwd: cwd, Branch: branch, Managed: managed, TokenHash: mission.Digest([]byte(token))}
		if attachment != nil {
			if e := s.attachBinding(r, *attachment, cwd, branch); e != nil {
				return e
			}
			a.Execution = "pi"
			a.SessionFile = attachment.SessionFile
		}
		started, e := s.startAttempt(r, st, a)
		if e != nil {
			return e
		}
		claim, e = s.emitClaim(*r, *started, token)
		if e != nil {
			return e
		}
		exe, _ := os.Executable()
		claim.Environment["MISSION_BIN"] = exe
		return nil
	})
	_ = r
	return claim, e
}
func (s *App) pickup(repo, agent, session, cwd string) (mission.Claim, error) {
	if agent == "" {
		return mission.Claim{}, mission.Problem("agent_required", "pickup requires --agent")
	}
	work, e := s.ready(repo)
	if e != nil {
		return mission.Claim{}, e
	}
	for _, w := range work {
		r, e := s.load(w.Handle)
		if e != nil {
			return mission.Claim{}, e
		}
		if r.Mission.Kind != "research" || (w.Step.Agent != "any" && w.Step.Agent != agent) {
			continue
		}
		c, e := s.claim(w.Handle, agent, session, cwd, false)
		if e == nil {
			return c, nil
		}
		if d, ok := e.(*mission.DomainError); !ok || (d.Code != "busy" && d.Code != "checkpoint_pending" && d.Code != "review_pending" && d.Code != "complete") {
			return c, e
		}
	}
	return mission.Claim{}, mission.Problem("no_work", "no ready research work matches this agent; writer missions use run with a worktree")
}
func (s *App) briefCurrent(r mission.Record) error {
	d, _ := s.Repo.Dir(r.Handle)
	b, e := os.ReadFile(filepath.Join(d, "mission.md"))
	if e != nil {
		return e
	}
	if mission.Digest(b) != r.State.SpecHash {
		return mission.Problem("brief_changed", "mission brief changed; explicit reconciliation required")
	}
	return nil
}

func (s *App) rebaseline(h string) error {
	_, e := s.Repo.Update(h, s.writer+": brief re-baselined", func(r *mission.Record) error {
		if len(r.State.Attempts) > 0 || requireOpen(*r) != nil {
			return mission.ErrNoWrite
		}
		d, e := s.Repo.Dir(r.Handle)
		if e != nil {
			return e
		}
		b, e := os.ReadFile(filepath.Join(d, "mission.md"))
		if e != nil {
			return e
		}
		if mission.Digest(b) == r.State.SpecHash {
			return mission.ErrNoWrite
		}
		fresh := mission.StateFor(r.Mission, mission.Digest(b))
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
	seq := len(r.State.Attempts) + 1
	artifact := filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%03d", seq), st.Output))
	if _, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, artifact); e != nil {
		return nil, e
	}
	a.ID, a.Sequence, a.Step, a.Status = mission.UID("attempt-"), seq, st.ID, "running"
	a.Started, a.Updated, a.Machine = mission.Now(), mission.Now(), s.Catalog.Machine()
	a.SpecHash, a.Artifact, a.Events = r.State.SpecHash, artifact, []mission.Event{}
	a.Definition = &st
	// The snapshot stays the step definition alone: the attempt line the
	// seat reads is rendered from this record, never stored here.
	a.Brief = assignedBrief(r.Mission, st)
	// One version event per attempt: the build that claims and the Rex it
	// runs on, read here so a later reader never has to infer either from
	// timing.
	a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "version", At: mission.Now(), Tool: "mission", Summary: versionSummary(rexVersionRead())})
	r.State.Attempts = append(r.State.Attempts, a)
	r.State.Active = a.ID
	r.State.Current = st.ID
	r.State.Status = "running"
	r.State.Steps[st.ID] = mission.StepState{Status: "running", Attempt: a.ID}
	return &r.State.Attempts[len(r.State.Attempts)-1], nil
}

const ownerKey = "\x00owner"

func ownerShell() error {
	if os.Getenv("MISSION_TOKEN") != "" || os.Getenv("MISSION_ATTEMPT") != "" {
		return mission.Problem("owner_only", "owner commands are for the human, not a running attempt")
	}
	return nil
}

func staleAttempt(h, id string) error {
	return mission.Problem("stale_attempt", "attempt %s is not the mission's active attempt; release it as the owner with:\n  mission abandon %s --attempt %s --owner --note TEXT", id, h, id)
}

func authorize(h string, a *mission.Attempt, token string) error {
	if token == ownerKey {
		return nil
	}
	if token == "" || subtle.ConstantTimeCompare([]byte(a.TokenHash), []byte(mission.Digest([]byte(token)))) != 1 {
		return mission.Problem("not_owner", "attempt token does not match; use the token returned by claim, or close it as the owner with:\n  mission finish %s --attempt %s --owner", h, a.ID)
	}
	if a.Machine != platform.Machine() {
		return mission.Problem("foreign_host", "attempt %s belongs to host %s; close it from here as the owner with:\n  mission finish %s --attempt %s --owner", a.ID, a.Machine, h, a.ID)
	}
	return nil
}
