package runs

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/git"
)

type OpenView struct {
	Handle  string `json:"handle"`
	Step    string `json:"step"`
	Run     string `json:"run"`
	Action  string `json:"action"`
	Command string `json:"command,omitempty"`
	Machine string `json:"machine"`
	Window  string `json:"window,omitempty"`
}

type Opener struct {
	Ledger *ledger.Ledger
	Claims *claims.Claims
	Seats  *seat.Seats
	Files  artifacts.Files
	Host   git.Host
}

func (s *Opener) Open(h, stepID, runID string, run bool) (OpenView, error) {
	out := OpenView{Handle: h, Step: stepID}
	r, e := s.Ledger.Load(h)
	if e != nil {
		return out, e
	}
	a, e := runToOpen(r, stepID, runID)
	if e != nil {
		return out, e
	}
	out.Step, out.Run, out.Machine = a.Step, a.ID, a.Machine
	if a.Machine != s.Host.Machine() {
		out.Action = "remote"
		out.Command = fmt.Sprintf("ssh %s mission open %s %s %s", a.Machine, h, a.Step, a.ID)
		return out, nil
	}
	v, e := s.Claims.ClaimOf(a)
	if e != nil {
		s.Ledger.Log(r, a.ID, e)
	}
	if v.State == claims.ClaimLive && a.Seat != nil && a.Seat.Mux == "rex" && a.Seat.Block != "" {
		session, e := s.Seats.SessionOf(a.Seat)
		if e != nil {
			return out, e
		}
		if e := s.Seats.Focus(session, a.Seat.Block); e != nil {
			return out, e
		}
		out.Action, out.Window = "focused", a.Seat.Window
		return out, nil
	}
	command, transcript := s.reopenCommand(r, a)
	if command == "" {
		return out, mission.Problem("not_found", "run %s has no session to resume and no transcript to read", a.ID)
	}
	out.Command, out.Action = command, "print"
	if e != nil && !transcript {
		return out, nil
	}
	here := harness.SeatFromEnv()
	if here == nil {
		return out, nil
	}
	shell := seat.LoginShell()
	state := strings.Join(ledger.ShellWords(ledger.StateEnv(s.Files.Root())), " ")
	line := "exec env " + state + " " + command
	if !run && !transcript {
		line = fmt.Sprintf("printf '%%s\\n' %s; exec env %s %s -l", ledger.ShellQuote("Resume with: "+command), state, ledger.ShellQuote(shell))
	}
	session, e := s.Seats.SessionOf(here)
	if e != nil {
		return out, e
	}
	label := fmt.Sprintf("%s %s %s", r.Mission.Slug, a.Step, a.Agent)
	window, _, e := s.Seats.Window(session, label, label, a.Cwd, line)
	if e != nil {
		return out, e
	}
	out.Action, out.Window = "window", window
	if transcript {
		out.Action = "transcript"
	}
	return out, nil
}

func runToOpen(r mission.Record, stepID, runID string) (mission.Attempt, error) {
	if runID != "" {
		a, e := mission.FindAttempt(&r.State, runID)
		if e != nil {
			return mission.Attempt{}, e
		}
		return *a, nil
	}
	if stepID == "" {
		stepID = r.State.Current
	}
	for i := len(r.State.Attempts) - 1; i >= 0; i-- {
		if a := r.State.Attempts[i]; a.Step == stepID {
			return a, nil
		}
	}
	return mission.Attempt{}, mission.Problem("not_found", "%s has no runs to open", cmp.Or(stepID, r.Handle))
}

func (s *Opener) reopenCommand(r mission.Record, a mission.Attempt) (string, bool) {
	if hs, e := harness.Named(a.Harness); e == nil && hs.CanResume() && a.SessionID != "" {
		argv := []string{}
		for _, part := range harness.Expand(hs.Resume, map[string]string{"session": a.SessionID, "message": ""}) {
			if part != "" {
				argv = append(argv, shellWord(part))
			}
		}
		return strings.Join(argv, " "), false
	}
	for _, p := range []string{a.SessionFile, s.vaultFile(r, a.Transcript), s.vaultFile(r, filepath.Join(filepath.Dir(a.Artifact), "session.log"))} {
		if p == "" {
			continue
		}
		if _, e := os.Stat(p); e == nil {
			return "less " + shellWord(p), true
		}
	}
	return "", false
}

func (s *Opener) vaultFile(r mission.Record, rel string) string {
	if rel == "" || rel == "." {
		return ""
	}
	p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, rel)
	if e != nil {
		return ""
	}
	return p
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:@=+,-]+$`)

func shellWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return ledger.ShellQuote(s)
}
