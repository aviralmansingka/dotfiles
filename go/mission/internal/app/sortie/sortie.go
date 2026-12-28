package sortie

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/git"
)

type Sorties struct {
	Ledger   *ledger.Ledger
	Captains *Captains
	Claims   *claims.Claims
	Worktree *claims.Worktree
	Seats    *seat.Seats
	Files    artifacts.Files
	Host     git.Host
	Order    *mission.Order
}

type CaptainView struct {
	Handle      string                `json:"handle"`
	Status      mission.MissionStatus `json:"status"`
	Sortie      int                   `json:"sortie"`
	Captain     string                `json:"captain"`
	SessionFile string                `json:"session_file"`
	Brief       string                `json:"brief"`
	Seat        *mission.Seat         `json:"seat,omitempty"`
	Headless    bool                  `json:"headless,omitempty"`
	Action      string                `json:"action,omitempty"`
	Command     string                `json:"command,omitempty"`
	Runs        []resumedRun          `json:"runs,omitempty"`
}

type resumedRun struct {
	Run     string `json:"run"`
	Step    string `json:"step"`
	Action  string `json:"action"`
	Command string `json:"command,omitempty"`
}

func (s *Sorties) move(h, actor string, mv mission.Move, also func(*mission.Record) error) (mission.Record, error) {
	return s.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.State.Carry(s.Order); e != nil {
			return e
		}
		mv.At, mv.Captain = mission.Now(), ledger.CaptainName(*r)
		st, e := mission.Transition(*r, mv, actor)
		if e != nil {
			return e
		}
		if mv.Event == "seat" || mv.Event == "reopen" && !mv.Scratch {
			if e := s.Worktree.Abandon(*r); e != nil {
				return e
			}
		}
		r.State = st
		if also != nil {
			return also(r)
		}
		return nil
	})
}

func (s *Sorties) Start(h, actor string) (CaptainView, error) {
	return s.start(h, actor, mission.Move{Event: "start"})
}

func (s *Sorties) StartOnRequest(h, actor string, source int64) (CaptainView, error) {
	return s.start(h, actor, mission.Move{Event: "start_delegated", Request: source})
}

func (s *Sorties) start(h, actor string, mv mission.Move) (CaptainView, error) {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return CaptainView{}, e
	}
	if _, e = mission.Transition(r, mv, actor); e != nil {
		return CaptainView{}, e
	}
	home, e := s.Worktree.Home(r)
	if e != nil {
		return CaptainView{}, e
	}
	if home != "" && home != s.Host.Machine() {
		return CaptainView{}, mission.Problem("wrong_machine", "%s runs on %s, not %s; start it there, or tag @commander in m/%s, who answers from %s", h, home, s.Host.Machine(), h, home)
	}
	if r.Mission.Kind == "implementation" && r.State.Runtime == nil {
		if _, e = s.Worktree.Workspace(h, "", "", ""); e != nil {
			return CaptainView{}, e
		}
	}
	if _, e = s.move(h, actor, mv, nil); e != nil {
		return CaptainView{}, e
	}
	return s.Captains.Seat(h, false)
}

func (s *Sorties) NextSortie(h string) error {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return e
	}
	if _, e = s.move(h, ledger.CaptainName(r), mission.Move{Event: "seat"}, nil); e != nil {
		return e
	}
	_, e = s.Captains.Seat(h, false)
	return e
}

func (s *Sorties) Stop(h, note, actor string) (ledger.RecordView, error) {
	r, e := s.move(h, actor, mission.Move{Event: "stop", Note: note}, func(r *mission.Record) error {
		r.State.StopRuns(cmp.Or(ledger.TrimNote(note), "the general stopped the mission"))
		return nil
	})
	return ledger.View(r), e
}

func (s *Sorties) Resume(h, actor string) (CaptainView, error) {
	var paused []mission.Attempt
	_, e := s.move(h, actor, mission.Move{Event: "resume"}, func(r *mission.Record) error {
		paused = nil
		for _, a := range r.State.StoppedRuns() {
			if a.Machine == s.Host.Machine() && !a.ProcessExited && claims.ProcessLive(a) {
				return mission.Problem("still_stopping", "run %s is still ending its harness (pid %d); resume again once it exits", a.ID, a.PID)
			}
			r.State.ResumeRun(a.ID)
			run, _ := mission.FindAttempt(&r.State, a.ID)
			paused = append(paused, *run)
		}
		return nil
	})
	if e != nil {
		return CaptainView{}, e
	}
	return s.restart(h, paused)
}

func (s *Sorties) restart(h string, paused []mission.Attempt) (CaptainView, error) {
	v, e := s.Captains.Seat(h, true)
	if e != nil {
		return v, e
	}
	anchor := v.Seat
	if v.Action == "remote" {
		anchor = nil
	}
	for _, a := range paused {
		run, e := s.restartRun(h, a, anchor)
		if e != nil {
			return v, e
		}
		v.Runs = append(v.Runs, run)
	}
	return v, nil
}

func (s *Sorties) restartRun(h string, a mission.Attempt, captain *mission.Seat) (resumedRun, error) {
	out := resumedRun{Run: a.ID, Step: a.Step, Action: "started"}
	r, e := s.Ledger.Load(h)
	if e != nil {
		return out, e
	}
	req := harness.Run{Step: a.Step, Harness: cmp.Or(a.Harness, harness.Label(r, a.Step, "harness", "pi")), Model: harness.Label(r, a.Step, "model", ""), Here: true, Resume: true}
	if a.Machine != s.Host.Machine() {
		line := s.Seats.RunLine("mission", h, a, req)
		out.Action, out.Command = "remote", fmt.Sprintf("ssh %s %s", a.Machine, strings.TrimPrefix(line, "exec "))
		return out, nil
	}
	if captain != nil && captain.Mux == "rex" {
		seat, e := s.Seats.Float(h, a, req, captain)
		if e != nil {
			return out, e
		}
		_, e = s.Ledger.Update(h, func(r *mission.Record) error {
			run, e := mission.FindAttempt(&r.State, a.ID)
			if e == nil {
				run.Seated(&seat)
			}
			return e
		})
		return out, e
	}
	args := []string{"run", h, a.Step, "--harness", req.Harness, "--here", "--resume", "--headless"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	env := append([]string{"MISSION_RUN=" + a.ID}, ledger.StateEnv(s.Files.Root())...)
	if actor := seat.RunActor(a); actor != "" {
		env = append(env, "MISSION_ACTOR="+actor)
	}
	return out, s.Seats.Detach(r, filepath.Join("artifacts", fmt.Sprintf("%03d", a.Sequence), "resume.log"), env, args...)
}

func (s *Sorties) ReopenMission(h, from, actor string) (CaptainView, error) {
	if from != "" && from != "scratch" {
		return CaptainView{}, mission.Problem("usage", "reopen takes --from scratch or nothing, not %q", from)
	}
	scratch := from == "scratch"
	_, e := s.move(h, actor, mission.Move{Event: "reopen", Scratch: scratch}, func(r *mission.Record) error {
		r.State.ClearClosure()
		if !scratch {
			return nil
		}
		b := r.State.Runtime
		if b == nil {
			return mission.Problem("worktree_required", "a scratch reopen cuts its branch in the mission worktree; prepare it with mission workspace %s", h)
		}
		branch := r.State.Sorties[len(r.State.Sorties)-1].Branch
		if e := s.Worktree.CutSortieBranch(h, b, branch); e != nil {
			return e
		}
		r.State.MoveBranch(branch)
		return nil
	})
	if e != nil {
		return CaptainView{}, e
	}
	return s.Captains.Seat(h, false)
}
