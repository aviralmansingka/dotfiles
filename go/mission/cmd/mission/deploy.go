package main

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

var rexVersionArgs = []string{"--version"}

var rexVersionRead = rexVersion

const rexVersionTimeout = 2 * time.Second

func rexVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), rexVersionTimeout)
	defer cancel()
	out, e := exec.CommandContext(ctx, "rex", rexVersionArgs...).CombinedOutput()
	if e != nil {
		return versionUnknown
	}
	return firstLine(string(out))
}

func firstLine(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			l = strings.TrimSpace(strings.TrimPrefix(l, "rex"))
			if l == "" {
				return versionUnknown
			}
			return l
		}
	}
	return versionUnknown
}

type Deployment struct {
	Handle          string `json:"handle"`
	Mux             string `json:"mux"`
	Session         string `json:"session"`
	SessionCreated  bool   `json:"session_created"`
	CaptainWindow   string `json:"captain_window"`
	CaptainWindowID string `json:"captain_window_id,omitempty"`
	Pane            string `json:"pane,omitempty"`
	SessionFile     string `json:"session_file,omitempty"`
	Focused         bool   `json:"focused"`
	LaunchID        string `json:"launch_id,omitempty"`
	Ack             string `json:"ack"`
	Acknowledged    bool   `json:"acknowledged"`
}

func (s *App) deploy(h, mux string) (Deployment, error) {
	ad, e := seatFor(mux)
	if e != nil {
		return Deployment{}, e
	}
	p, e := s.plan(h, mux, "")
	if e != nil {
		return Deployment{}, e
	}
	launchID, e := s.reserveLaunch(h)
	if e != nil {
		return Deployment{}, e
	}
	if launchID != "" {
		p.CaptainBrief = captainPrompt(h, launchID)
	}
	d := Deployment{Handle: h, Mux: mux, Session: p.Session, CaptainWindow: p.CaptainWindow, LaunchID: launchID, Ack: p.Ack}
	ids, e := ad.sessions()
	if e != nil {
		return d, e
	}
	army, seated := ids[p.Session]
	if !seated {
		if army, e = ad.ensureSession(p.Session, p.CommanderWindow, p.Cwd); e != nil {
			return d, e
		}
		d.SessionCreated = true
	} else if st, e := ad.window(army, p.CaptainWindow); e != nil {
		return d, e
	} else if st.Live {
		if e := ad.focus(army, st.Window); e != nil {
			return d, e
		}
		d.CaptainWindowID, d.Pane, d.Focused = st.Window, st.Block, true
	} else if st.Window != "" {
		if e := ad.clear(army, st.Window); e != nil {
			return d, e
		}
	}
	if !d.Focused {
		seat, e := ad.place(p, army)
		if e != nil {
			return d, e
		}
		d.CaptainWindowID, d.Pane, d.SessionFile = seat.Window, seat.Pane, seat.SessionFile
		if seat.SessionFile != "" && d.LaunchID != "" {
			if _, e := s.launch(h, seat.SessionFile, d.LaunchID); e != nil {
				return d, e
			}
		}
	}
	ack, e := s.ack(h)
	if e != nil {
		return d, e
	}
	d.Ack, d.Acknowledged = text(ack["ack"]), ack["acknowledged"] == true
	return d, nil
}

func (s *App) reserveLaunch(h string) (string, error) {
	r, e := s.load(h)
	if e != nil {
		return "", e
	}
	if e = requireOpen(r); e != nil {
		return "", e
	}
	b := r.State.Runtime
	if b == nil {
		return "", mission.Problem("worktree_required", "prepare the mission worktree first:\n  mission workspace %s", h)
	}
	if b.LaunchID != "" || b.SessionID != "" {
		return b.LaunchID, nil
	}
	var id string
	_, e = s.update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		if b := r.State.Runtime; b != nil {
			if b.LaunchID == "" && b.SessionID == "" {
				b.LaunchID = mission.UID("launch-")
			}
			id = b.LaunchID
		}
		return nil
	})
	return id, e
}
