package runs

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/git"
)

type Copies interface {
	Copy(from, dir, commit string) error
	DropIfClean(dir string) (bool, error)
}

type Agents struct {
	*Opener
	Checkouts   git.Checkouts
	Refs        git.Refs
	Copies      Copies
	Exe         string
	Reseat      func(handle string) error
	CaptainArgv func() []string
	Dispatcher  func() bool
}

type AgentView struct {
	Actor    string `json:"actor"`
	Handle   string `json:"handle,omitempty"`
	Step     string `json:"step,omitempty"`
	Run      string `json:"run,omitempty"`
	Machine  string `json:"machine,omitempty"`
	Action   string `json:"action"`
	Command  string `json:"command,omitempty"`
	Session  string `json:"session,omitempty"`
	Window   string `json:"window,omitempty"`
	Block    string `json:"block,omitempty"`
	Worktree string `json:"worktree,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

const (
	ActFocused     = "focused"
	ActMaximized   = "maximized"
	ActRevived     = "revived"
	ActTranscript  = "transcript"
	ActReseated    = "reseated"
	ActTab         = "tab"
	ActFollowing   = "following"
	ActRemote      = "remote"
	ActUnavailable = "unavailable"
)

const DispatchUnit = "mission-dispatch-commander"

func Profile(actor string) string {
	if _, p, ok := strings.Cut(actor, "/"); ok {
		return p
	}
	if _, e := mission.RoleOf(actor); e == nil {
		return actor
	}
	return ""
}

func ReviveLabel(profile string) string { return "revive " + profile }

func (s *Agents) OpenActor(actor, acting string, here *mission.Seat) (AgentView, error) {
	profile := Profile(actor)
	v := AgentView{Actor: profile}
	role, e := mission.RoleOf(profile)
	switch {
	case e != nil || role == mission.RoleGeneral:
		v.Action, v.Reason = ActUnavailable, fmt.Sprintf("%s is not an agent", actor)
		return v, nil
	case role == mission.RoleCommander:
		return s.commander(v, here)
	case role == mission.RoleCaptain:
		return s.captain(v, acting, here)
	}
	return s.crew(v, acting)
}

func (s *Agents) commander(v AgentView, here *mission.Seat) (AgentView, error) {
	if here != nil {
		if session, e := s.Seats.SessionOf(here); e == nil {
			if block, alive := s.Seats.Find(session, "block", seat.CommanderTab); alive {
				v.Action, v.Session, v.Block = ActFocused, session, block
				return v, s.Seats.Focus(session, block)
			}
		}
	}
	v.Command = "journalctl --user -f -n 200 -u " + DispatchUnit
	if here == nil || s.Dispatcher == nil || !s.Dispatcher() {
		v.Action, v.Reason = ActRemote, "the commander runs headless under the dispatcher on the lab"
		return v, nil
	}
	return s.follow(v, here, "commander log", v.Command)
}

func (s *Agents) follow(v AgentView, anchor *mission.Seat, label, command string) (AgentView, error) {
	session, e := s.Seats.SessionOf(anchor)
	if e != nil {
		return v, e
	}
	view, e := s.Seats.Layout(session)
	if e != nil {
		return v, e
	}
	window, _ := seat.Holding(view, anchor.Block)
	if window == "" {
		window = anchor.Window
	}
	cwd, _ := os.UserHomeDir()
	at, e := s.Seats.Overlay(session, window, label, cwd, command)
	if e != nil {
		return v, e
	}
	v.Action, v.Session, v.Window, v.Block = ActFollowing, session, at.Window, at.Block
	return v, nil
}

func (s *Agents) captainRecord(profile string) (mission.Record, bool, error) {
	all, e := s.Ledger.List()
	if e != nil {
		return mission.Record{}, false, e
	}
	var found *mission.Record
	for i := range all {
		r := all[i]
		if ledger.CaptainName(r) != profile {
			continue
		}
		if found == nil || r.State.Status == mission.StatusRunning {
			found = &all[i]
		}
	}
	if found == nil {
		return mission.Record{}, false, nil
	}
	return *found, true, nil
}

func (s *Agents) captain(v AgentView, acting string, here *mission.Seat) (AgentView, error) {
	r, ok, e := s.captainRecord(v.Actor)
	if e != nil || !ok {
		v.Action, v.Reason = ActUnavailable, "no ledger record for "+v.Actor
		return v, e
	}
	v.Handle = r.Handle
	n := r.State.Sortie
	var so mission.Sortie
	if n >= 1 && n <= len(r.State.Sorties) {
		so = r.State.Sorties[n-1]
	}
	v.Machine = cmp.Or(so.Machine, s.Host.Machine())
	if v.Machine != s.Host.Machine() {
		return s.remote(v), nil
	}
	live := n >= 1 && !ledger.Relieved(r, n) && r.State.Status == mission.StatusRunning
	if live && so.Seat == nil {
		log, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("sortie-%d", n), "captain.log")))
		if e != nil || here == nil {
			v.Action, v.Reason = ActUnavailable, v.Actor+" runs headless"
			return v, e
		}
		return s.follow(v, here, v.Actor+" log", "exec tail -n 200 -F "+ledger.ShellQuote(log))
	}
	if live && so.Seat.Mux == "rex" {
		session, e := s.Seats.SessionOf(so.Seat)
		if e != nil {
			return v, e
		}
		if _, alive := s.Seats.Find(session, "block", so.Seat.Block); alive {
			v.Session, v.Window, v.Block = session, so.Seat.Window, so.Seat.Block
			v.Action = ActFocused
			return v, s.Seats.Focus(session, so.Seat.Block)
		}
		if e := mission.Allow(Profile(acting), "resume"); e != nil || s.Reseat == nil {
			v.Action, v.Reason = ActUnavailable, v.Actor+"'s pane is gone; only the general may seat it again"
			return v, nil
		}
		v.Action = ActReseated
		if e := s.Reseat(r.Handle); e != nil {
			return v, e
		}
		v.Session, e = s.Seats.Project(r)
		return v, e
	}
	if e := mission.Allow(Profile(acting), "revive"); e == nil && !live {
		if session, block, e := (Waker{s}).converse(r, "", false); e == nil {
			v.Action, v.Session, v.Block = ActRevived, session, block
			return v, s.Seats.Focus(session, block)
		}
	}
	return s.captainTab(v, r, so)
}

func (s *Agents) captainTab(v AgentView, r mission.Record, so mission.Sortie) (AgentView, error) {
	session, e := s.Seats.Home(r, so.Seat)
	if e != nil {
		return v, e
	}
	label := captainLabel(r)
	view, e := s.Seats.Layout(session)
	if e != nil {
		return v, e
	}
	if window, block := seat.WindowLabelled(view, label); block != "" {
		v.Action, v.Session, v.Window, v.Block = ActTab, session, window, block
		return v, s.Seats.Focus(session, block)
	}
	cwd := ""
	if r.State.Runtime != nil {
		cwd = r.State.Runtime.Cwd
	}
	if info, e := os.Stat(cwd); e != nil || !info.IsDir() {
		cwd, _ = os.UserHomeDir()
	}
	resume := fmt.Sprintf("mission captain %s --sortie %d --resume", r.Handle, r.State.Sortie)
	note := fmt.Sprintf("%s ended (%s is %s). Resume with: %s", v.Actor, r.Handle, cmp.Or(string(r.State.Status), "closed"), resume)
	line := fmt.Sprintf("printf '%%s\\n' %s; exec %s -l", ledger.ShellQuote(note), ledger.ShellQuote(seat.LoginShell()))
	window, block, e := s.Seats.Window(session, label, label, cwd, line)
	if e != nil {
		return v, e
	}
	v.Action, v.Session, v.Window, v.Block, v.Command = ActTab, session, window, block, resume
	return v, nil
}

func (s *Agents) remote(v AgentView) AgentView {
	v.Action = ActRemote
	v.Command = fmt.Sprintf("ssh %s mission open --actor %s", v.Machine, v.Actor)
	return v
}

func (s *Agents) attemptOf(profile string) (mission.Record, mission.Attempt, bool, error) {
	all, e := s.Ledger.List()
	if e != nil {
		return mission.Record{}, mission.Attempt{}, false, e
	}
	var owner mission.Record
	var latest *mission.Attempt
	for _, r := range all {
		for i := range r.State.Attempts {
			a := r.State.Attempts[i]
			if a.Agent == profile && (latest == nil || a.Started > latest.Started) {
				latest, owner = &a, r
			}
		}
	}
	if latest == nil {
		return owner, mission.Attempt{}, false, nil
	}
	return owner, *latest, true, nil
}

func (s *Agents) crew(v AgentView, acting string) (AgentView, error) {
	r, a, ok, e := s.attemptOf(v.Actor)
	if e != nil || !ok {
		v.Action, v.Reason = ActUnavailable, "no ledger record for "+v.Actor
		return v, e
	}
	v.Handle, v.Step, v.Run, v.Machine = r.Handle, a.Step, a.ID, cmp.Or(a.Machine, s.Host.Machine())
	if v.Machine != s.Host.Machine() {
		return s.remote(v), nil
	}
	anchor := captainSeat(r, a)
	session, e := s.Seats.Home(r, anchor)
	if e != nil {
		return v, e
	}
	for _, at := range []*mission.Seat{a.Seat, {Block: ReviveLabel(v.Actor)}} {
		if at == nil || at.Block == "" || at.Mux != "" && at.Mux != "rex" {
			continue
		}
		block, alive := s.Seats.Find(session, "block", at.Block)
		if !alive {
			continue
		}
		view, e := s.Seats.Layout(session)
		if e != nil {
			return v, e
		}
		window, layer := seat.Holding(view, block)
		v.Action, v.Session, v.Window, v.Block = ActMaximized, session, window, block
		return v, s.Seats.Maximize(session, mission.Seat{Block: block, Layer: layer})
	}
	if mission.Active(a) {
		v.Action, v.Reason = ActUnavailable, v.Actor+" is running without a Rex pane"
		if command, _ := s.reopenCommand(r, a); command != "" {
			v.Command = command
		}
		return v, nil
	}
	if e := mission.Allow(Profile(acting), "revive"); e != nil {
		v.Action, v.Reason = ActUnavailable, fmt.Sprintf("only the general revives %s; you act as %s", v.Actor, cmp.Or(Profile(acting), "nobody"))
		return v, nil
	}
	window, e := s.captainWindow(session, r, anchor)
	if e != nil {
		return v, e
	}
	hs, he := harness.Named(cmp.Or(a.Harness, "pi"))
	if he != nil || !hs.CanResume() || a.SessionID == "" {
		command, transcript := s.reopenCommand(r, a)
		if !transcript {
			v.Action, v.Reason = ActUnavailable, v.Actor+" has no session to resume and no transcript to read"
			return v, nil
		}
		at, e := s.Seats.Overlay(session, window, ReviveLabel(v.Actor), a.Cwd, "exec "+command)
		v.Action, v.Session, v.Window, v.Block, v.Command = ActTranscript, session, window, at.Block, command
		return v, e
	}
	cwd, commit, e := s.ReviveCwd(r, a)
	if e != nil {
		v.Action, v.Reason = ActUnavailable, e.Error()
		return v, nil
	}
	line := Waker{s}.reviveLine(v.Actor, cwd, false)
	at, e := s.Seats.Overlay(session, window, ReviveLabel(v.Actor), cwd, line)
	v.Action, v.Session, v.Window, v.Block = ActRevived, session, window, at.Block
	if cwd != a.Cwd {
		v.Worktree, v.Commit = cwd, commit
	}
	return v, e
}

func captainSeat(r mission.Record, a mission.Attempt) *mission.Seat {
	for _, n := range []int{a.Sortie, r.State.Sortie} {
		if n >= 1 && n <= len(r.State.Sorties) {
			if so := r.State.Sorties[n-1]; so.Seat != nil && so.Seat.Mux == "rex" {
				return so.Seat
			}
		}
	}
	return nil
}

func (s *Agents) captainWindow(session string, r mission.Record, anchor *mission.Seat) (string, error) {
	(Waker{s}).seated(session, anchor, ledger.CaptainName(r))
	view, e := s.Seats.Layout(session)
	if e != nil {
		return "", e
	}
	if anchor != nil {
		if window, _ := seat.Holding(view, anchor.Block); window != "" {
			return window, nil
		}
	}
	label := captainLabel(r)
	if window, _ := seat.WindowLabelled(view, label); window != "" {
		return window, nil
	}
	if home, block, e := (Waker{s}).converse(r, "", true); e == nil && home == session {
		if view, e = s.Seats.Layout(session); e != nil {
			return "", e
		}
		if window, _ := seat.Holding(view, block); window != "" {
			return window, nil
		}
	}
	v, e := s.captainTab(AgentView{Actor: ledger.CaptainName(r)}, r, mission.Sortie{Seat: anchor})
	return v.Window, e
}

func (s *Agents) ReviveCwd(r mission.Record, a mission.Attempt) (cwd, commit string, err error) {
	if info, e := os.Stat(a.Cwd); e != nil || !info.IsDir() {
		return "", "", mission.Problem("worktree_gone", "its worktree %s no longer exists (mission %s is %s)", a.Cwd, r.Handle, cmp.Or(string(r.State.Status), "closed"))
	}
	busy := false
	for _, other := range r.State.Attempts {
		busy = busy || mission.Active(other) && other.ID != a.ID
	}
	branch, _ := s.Checkouts.Branch(a.Cwd)
	role, _ := mission.RoleOf(a.Agent)
	if !busy && (a.Branch == "" || branch == a.Branch) && !(role == mission.RoleJudge && a.Verifying != "") {
		return a.Cwd, "", nil
	}
	if cwd, commit, err = s.detach(r, a); err != nil {
		return "", "", err
	}
	if _, err = carrySession(a, a.SessionID, cwd); err != nil {
		return "", "", err
	}
	return cwd, commit, nil
}

func reviveDir(a mission.Attempt) string { return fmt.Sprintf("%s-%s-revive", a.Cwd, a.Step) }

func (s *Agents) detach(r mission.Record, a mission.Attempt) (cwd, commit string, err error) {
	role, _ := mission.RoleOf(a.Agent)
	if role == mission.RoleJudge {
		commit = a.Verifying
	}
	if commit == "" {
		branches := []string{a.Branch}
		if r.State.Runtime != nil {
			branches = append(branches, r.State.Runtime.Branch)
		}
		for _, branch := range branches {
			if branch != "" && commit == "" {
				commit, _ = s.Refs.Ref(a.Cwd, branch)
			}
		}
	}
	if commit == "" {
		return "", "", mission.Problem("no_commit", "%s has no commit to revive at: %s is gone", a.Agent, cmp.Or(a.Branch, "its branch"))
	}
	cwd = reviveDir(a)
	return cwd, commit, s.Copies.Copy(a.Cwd, cwd, commit)
}

func (s *Agents) Isolate(r mission.Record, a mission.Attempt, session string, shared bool) (cwd, moved string, err error) {
	if mission.Active(a) || r.State.Runtime == nil || r.State.Runtime.Cwd != a.Cwd && !claims.ManagedStep(r, a) {
		return a.Cwd, session, nil
	}
	cwd = reviveDir(a)
	if !shared {
		_, _ = s.Copies.DropIfClean(cwd)
	}
	_, _, err = s.detach(r, a)
	if kept := (*mission.DomainError)(nil); err != nil && !(errors.As(err, &kept) && kept.Code == "worktree_busy") {
		return "", "", err
	}
	moved, err = carrySession(a, session, cwd)
	return cwd, moved, err
}

func sessionIn(hs harness.Harness, a mission.Attempt, session, cwd string) (from, to string) {
	if hs.SessionIsFile() && !filepath.IsAbs(session) && session == a.SessionID {
		session = cmp.Or(a.SessionFile, session)
	}
	return session, hs.SessionIn(cwd, session)
}

func carrySession(a mission.Attempt, session, cwd string) (string, error) {
	hs, e := harness.Named(cmp.Or(a.Harness, "pi"))
	if e != nil {
		return session, nil
	}
	from, to := sessionIn(hs, a, session, cwd)
	src, dst := hs.TranscriptFile(a.Cwd, from), hs.TranscriptFile(cwd, to)
	if src == "" || dst == "" || src == dst {
		return to, nil
	}
	if _, e := os.Stat(dst); e == nil {
		return to, nil
	}
	b, e := os.ReadFile(src)
	if errors.Is(e, os.ErrNotExist) {
		return to, nil
	}
	if e == nil && hs.SessionIsFile() {
		b, e = headerIn(b, cwd)
	}
	if e == nil {
		e = os.MkdirAll(filepath.Dir(dst), 0o700)
	}
	if e == nil {
		e = os.WriteFile(dst, b, 0o600)
	}
	if e != nil {
		return "", mission.Problem("session_unmoved", "cannot move %s's session into %s: %v", a.Agent, cwd, e)
	}
	return to, nil
}

func headerIn(transcript []byte, cwd string) ([]byte, error) {
	line, rest, _ := bytes.Cut(transcript, []byte("\n"))
	head := map[string]json.RawMessage{}
	if e := json.Unmarshal(line, &head); e != nil {
		return nil, e
	}
	head["cwd"], _ = json.Marshal(cwd)
	line, e := json.Marshal(head)
	return append(append(line, '\n'), rest...), e
}

func CopyNote(cwd, step string) string {
	return fmt.Sprintf("You are in %s, a detached copy of %s's work, not the mission worktree: don't commit here. Changes go through the captain with `mission retry`.", cwd, step)
}

type Revived struct {
	Argv    []string
	Env     []string
	Harness string
	Session string
	Mission string
	Step    string
	Attempt string
}

func (s *Agents) Revival(profile, cwd string) (Revived, error) {
	if role, _ := mission.RoleOf(profile); role == mission.RoleCaptain {
		return Waker{s}.captainRevival(profile)
	}
	r, a, ok, e := s.attemptOf(profile)
	if e != nil {
		return Revived{}, e
	}
	if !ok {
		return Revived{}, mission.Problem("not_found", "no ledger record for %s", profile)
	}
	hs, e := harness.Named(cmp.Or(a.Harness, "pi"))
	if e != nil {
		return Revived{}, e
	}
	if !hs.CanResume() || a.SessionID == "" {
		return Revived{}, mission.Problem("not_found", "%s has no session to resume", profile)
	}
	session := a.SessionID
	message := fmt.Sprintf("You were woken to talk about %s of %s. No step is claimed for you, so don't complete or fail anything.", a.Step, r.Handle)
	if cwd != a.Cwd {
		message += " " + CopyNote(cwd, a.Step)
		_, session = sessionIn(hs, a, session, cwd)
	}
	out := Revived{Harness: hs.Name, Session: session, Mission: r.Handle, Step: a.Step, Attempt: a.ID, Env: noRun(profile, r.Handle)}
	if hs.Name == "pi" {
		out.Env, message = append(out.Env, "MISSION_REVIVED="+message), ""
	}
	argv := harness.Expand(hs.Resume, map[string]string{"session": session, "message": message})
	out.Argv = hs.WithModel(slices.DeleteFunc(argv, func(s string) bool { return s == "" }), a.RunModel())
	return out, nil
}

func IsReviveCopy(cwd string) bool { return strings.HasSuffix(cwd, "-revive") }
