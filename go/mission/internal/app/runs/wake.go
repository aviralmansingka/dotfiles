package runs

import (
	"cmp"
	"os"
	"strings"
	"time"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
)

const QuietExit = 30 * time.Minute

type Waker struct{ *Agents }

func (s Waker) Wake(profile, cwd string, shared bool) error {
	if role, _ := mission.RoleOf(profile); role == mission.RoleCaptain {
		r, ok, e := s.captainRecord(profile)
		if e == nil && !ok {
			e = mission.Problem("not_found", "no ledger record for %s", profile)
		}
		if e == nil {
			_, _, e = s.converse(r, cwd, true)
		}
		return e
	}
	r, a, ok, e := s.attemptOf(profile)
	if e != nil {
		return e
	}
	if !ok {
		return mission.Problem("not_found", "no ledger record for %s", profile)
	}
	anchor := captainSeat(r, a)
	session, e := s.Seats.Home(r, anchor)
	if e != nil {
		return e
	}
	if s.seated(session, a.Seat, profile) != "" {
		return nil
	}
	before, e := s.Seats.Layout(session)
	if e != nil {
		return e
	}
	window, e := s.captainWindow(session, r, anchor)
	if e != nil {
		return e
	}
	cwd, _, e = s.Isolate(r, a, a.SessionID, shared || Shared(s.Seats, r, a))
	if e != nil {
		return e
	}
	view, e := s.Seats.Layout(session)
	if e != nil {
		return e
	}
	if _, e = s.Seats.Minimized(view, session, window, ReviveLabel(profile), cwd, s.reviveLine(profile, cwd, true)); e != nil {
		return e
	}
	return s.Seats.Refocus(session, before)
}

func (s Waker) converse(r mission.Record, cwd string, tagged bool) (session, block string, err error) {
	n, profile := r.State.Sortie, ledger.CaptainName(r)
	if n < 1 || n > len(r.State.Sorties) || r.State.Sorties[n-1].Session == "" {
		return "", "", mission.Problem("not_found", "%s has no session to resume", profile)
	}
	so := r.State.Sorties[n-1]
	if so.Machine != "" && so.Machine != s.Host.Machine() {
		return "", "", mission.Problem("other_machine", "%s's session is on %s", profile, so.Machine)
	}
	if session, err = s.Seats.Home(r, so.Seat); err != nil {
		return "", "", err
	}
	if block = s.seated(session, so.Seat, profile); block != "" {
		return session, block, nil
	}
	before, err := s.Seats.Layout(session)
	if err != nil {
		return "", "", err
	}
	if open := r.State.Status == mission.StatusRunning || r.State.Status == mission.StatusWaiting; open && s.Reseat != nil {
		if err = s.Reseat(r.Handle); err != nil {
			return "", "", err
		}
		if r, _, err = s.captainRecord(profile); err != nil {
			return "", "", err
		}
		if at := r.State.Sorties[r.State.Sortie-1].Seat; at != nil {
			block = at.Block
		}
		return session, block, s.Seats.Refocus(session, before)
	}
	if r.State.Runtime != nil {
		cwd = cmp.Or(cwd, r.State.Runtime.Cwd)
	}
	if info, e := os.Stat(cwd); e != nil || !info.IsDir() {
		return "", "", mission.Problem("worktree_gone", "its worktree %s no longer exists", cwd)
	}
	if _, block, err = s.Seats.Tab(session, captainLabel(r), ReviveLabel(profile), cwd, s.reviveLine(profile, cwd, tagged)); err != nil {
		return "", "", err
	}
	return session, block, s.Seats.Refocus(session, before)
}

func (s Waker) seated(session string, at *mission.Seat, profile string) string {
	for _, at := range []*mission.Seat{at, {Block: ReviveLabel(profile)}} {
		if at == nil || at.Block == "" || at.Mux != "" && at.Mux != "rex" {
			continue
		}
		if block, alive := s.Seats.Find(session, "block", at.Block); alive {
			return block
		}
	}
	return ""
}

func (s Waker) reviveLine(profile, cwd string, tagged bool) string {
	parts := append([]string{"exec", "env", "-u", "MISSION_ACTOR"}, ledger.ShellWords(ledger.StateEnv(s.Files.Root()))...)
	parts = append(parts, ledger.ShellQuote(s.Exe), "revive", ledger.ShellQuote(profile), "--cwd", ledger.ShellQuote(cwd))
	if tagged {
		parts = append(parts, "--tagged")
	}
	return strings.Join(parts, " ")
}

func (s Waker) captainRevival(profile string) (Revived, error) {
	r, ok, e := s.captainRecord(profile)
	if e != nil {
		return Revived{}, e
	}
	if n := r.State.Sortie; !ok || n < 1 || n > len(r.State.Sorties) || r.State.Sorties[n-1].Session == "" {
		return Revived{}, mission.Problem("not_found", "%s has no session to resume", profile)
	}
	pi, _ := harness.Named("pi")
	session := r.State.Sorties[r.State.Sortie-1].Session
	argv := pi.WithModel(append(s.CaptainArgv(), "--session", session), r.Mission.Labels["captain_model"])
	note := "You were woken to talk about " + r.Handle + ", which is " + cmp.Or(string(r.State.Status), "closed") + ". Don't dispatch or retry any step."
	return Revived{Argv: argv, Harness: "pi", Session: session, Mission: r.Handle, Env: append(noRun(profile, ""), "MISSION_REVIVED="+note)}, nil
}

func Shared(seats *seat.Seats, r mission.Record, a mission.Attempt) bool {
	session, e := seats.Opened(r)
	if e != nil || session == "" {
		return false
	}
	for _, other := range r.State.Attempts {
		if other.Step != a.Step || other.Agent == a.Agent {
			continue
		}
		if _, alive := seats.Find(session, "block", ReviveLabel(other.Agent)); alive {
			return true
		}
	}
	return false
}

func (s Waker) CopyInUse(profile string) bool {
	r, a, ok, e := s.attemptOf(profile)
	return e == nil && ok && Shared(s.Seats, r, a)
}

func noRun(profile, handle string) []string {
	return []string{"MISSION_ACTOR=" + profile, "MISSION_HANDLE=" + handle, "MISSION_RUN=", "MISSION_ATTEMPT=", "MISSION_STEP=", "MISSION_BRIEF=", "MISSION_ARTIFACT="}
}

func captainLabel(r mission.Record) string { return "captain " + r.Mission.Slug }
