package claims

import (
	"cmp"
	"errors"
	"io"
	"path/filepath"
	"slices"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/domain/mission"
)

type Sessions interface {
	SessionHeader(file string) (mission.SessionHeader, error)
}

type HarnessAttach struct {
	Harness, SessionID, SessionFile, Actor, Run string
	PID                                         int
	Take                                        bool
}

func (s *Claims) AttachHarness(h, stepID string, req HarnessAttach) (mission.Claim, error) {
	hs, e := harness.Named(req.Harness)
	if e != nil {
		return mission.Claim{}, e
	}
	if req.SessionID == "" {
		return mission.Claim{}, mission.Problem("usage", "attach needs --session-id: mission attach REPO/SLUG --harness %s --session-id ID", hs.Name)
	}
	given := req.SessionFile
	if given == "" {
		if r, e := s.Ledger.Load(h); e == nil && r.State.Runtime != nil {
			req.SessionFile = hs.TranscriptFile(r.State.Runtime.Cwd, req.SessionID)
		}
	}
	var out mission.Claim
	found := false
	_, e = s.Ledger.Update(h, func(r *mission.Record) error {
		run := req.Run
		for _, a := range r.State.Held() {
			if run == "" && a.SessionID == req.SessionID {
				run = a.ID
			}
		}
		if run == "" {
			return mission.ErrNoWrite
		}
		a, e := r.ClaimedRun(stepID, run)
		if e != nil {
			return e
		}
		a.AttachHarness(hs.Name, req.SessionID, cmp.Or(given, hs.TranscriptFile(a.Cwd, req.SessionID)), req.PID, harness.SeatFromEnv())
		found = true
		out, e = s.EmitClaim(*r, *a)
		return e
	})
	if e != nil || found {
		return out, e
	}
	c, e := s.Claim(h, stepID, RunSpec{Actor: cmp.Or(req.Actor, hs.Name), Harness: hs.Name, SessionID: req.SessionID, SessionFile: req.SessionFile, Seat: harness.SeatFromEnv(), Take: req.Take})
	if e != nil || req.PID <= 0 {
		return c, e
	}
	_, e = s.Ledger.Update(h, func(r *mission.Record) error {
		a, e := r.State.HeldRun(c.Attempt.ID)
		if e != nil {
			return e
		}
		a.AdoptProcess(req.PID)
		c.Attempt = *a
		return nil
	})
	return c, e
}

func (s *Claims) validatePiSession(p *mission.PiAttachment) error {
	if p.SessionID == "" || p.SessionFile == "" || p.Cwd == "" || p.Workspace == "" || p.Pane == "" {
		return mission.Problem("usage", "attach needs session-id, session-file, cwd, workspace, and pane")
	}
	var e error
	p.Cwd, e = filepath.Abs(p.Cwd)
	if e != nil {
		return e
	}
	p.Cwd, e = filepath.EvalSymlinks(p.Cwd)
	if e != nil {
		return e
	}
	p.SessionFile, e = filepath.Abs(p.SessionFile)
	if e != nil {
		return e
	}
	p.SessionFile, e = filepath.EvalSymlinks(p.SessionFile)
	if e != nil {
		return e
	}
	h, e := s.Sessions.SessionHeader(p.SessionFile)
	if e != nil {
		return e
	}
	if errors.Is(h.HeaderErr, io.EOF) {
		return mission.Problem("invalid_session", "Pi session file has no header")
	}
	if h.HeaderErr != nil || h.Type != "session" || h.ID != p.SessionID {
		return mission.Problem("invalid_session", "Pi header identity does not match")
	}
	actual, e := filepath.EvalSymlinks(h.Cwd)
	if e != nil || actual != p.Cwd {
		return mission.Problem("session_cwd_mismatch", "Pi session header must name the mission worktree")
	}
	return nil
}

func (s *Claims) Attach(h string, p mission.PiAttachment) (mission.Claim, error) {
	if r, e := s.Ledger.Load(h); e != nil {
		return mission.Claim{}, e
	} else if e = r.RequireOpen(); e != nil {
		return mission.Claim{}, e
	}
	if e := s.validatePiSession(&p); e != nil {
		return mission.Claim{}, e
	}
	var c mission.Claim
	var found bool
	_, e := s.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		held := r.State.Held()
		i := slices.IndexFunc(held, func(a *mission.Attempt) bool {
			return p.Run == a.ID || a.Execution == "pi" && a.SessionID == p.SessionID
		})
		if i < 0 {
			return mission.ErrNoWrite
		}
		a := held[i]
		if a.Execution != "pi" || a.SessionID != p.SessionID {
			branch := ""
			if r.State.Runtime != nil {
				branch = r.State.Runtime.Branch
			}
			a.AttachPi(p, branch)
		}
		if e := s.Worktree.Bind(r, p, p.Cwd, a.Branch); e != nil {
			return e
		}
		var e error
		if c, e = s.EmitClaim(*r, *a); e != nil {
			return e
		}
		found = true
		return nil
	})
	if e != nil || found {
		return c, e
	}
	return s.Claim(h, "", RunSpec{Actor: cmp.Or(p.Agent, "mission-worker"), Harness: "pi", SessionID: p.SessionID, SessionFile: p.SessionFile, Cwd: p.Cwd, Pi: &p, Seat: &mission.Seat{Mux: "rex", Session: p.Workspace, Block: p.Pane}})
}
