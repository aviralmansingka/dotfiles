package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/proc"
	"mission.local/prototype/internal/ui/holotable"
)

const remoteOpenTimeout = 20 * time.Second

type holotableAgents struct {
	load func() (*app, error)
	here func() *mission.Seat
}

func newHolotableAgents(vault string) holotableAgents {
	return holotableAgents{
		load: func() (*app, error) { return loadApp(vault, "mission open") },
		here: harness.SeatFromEnv,
	}
}

func (c holotableAgents) Open(t holotable.AgentTarget, acting string) (holotable.AgentResult, error) {
	s, e := c.load()
	if e != nil {
		return holotable.AgentResult{}, e
	}
	actor, from := t.Author, ""
	if actor == "" {
		if t.FromMessage {
			from = " (from labels)"
		}
		if actor, e = labelledActor(s, t); e != nil || actor == "" {
			return holotable.AgentResult{Flash: fmt.Sprintf("%s %s has no agent yet", t.Handle, t.Step)}, e
		}
	}
	profile := runs.Profile(actor)
	here := c.here()
	if here == nil {
		command := "mission open --actor " + profile
		return holotable.AgentResult{Flash: "not in Rex · copied: " + command, Copy: command}, nil
	}
	v, e := s.agents().OpenActor(actor, acting, here)
	if e != nil {
		return holotable.AgentResult{}, e
	}
	if v.Action == runs.ActRemote && v.Machine != "" {
		return c.remote(s, v, acting, from), nil
	}
	return holotable.AgentResult{Flash: agentFlash(v) + from + show(s, v, here), Copy: copyFor(v)}, nil
}

func show(s *app, v runs.AgentView, here *mission.Seat) string {
	if v.Session == "" {
		return ""
	}
	if session, e := s.seats().SessionOf(here); e != nil || session == v.Session {
		return ""
	}
	argv := []string{"rex", "do", "session.select", "session_id=" + v.Session}
	if v.Window != "" {
		argv = append(argv, "window_id="+v.Window)
	}
	if _, e := runQuiet(s, argv); e != nil {
		return " · switch to its project's Rex session to see it"
	}
	return ""
}

func labelledActor(s *app, t holotable.AgentTarget) (string, error) {
	r, e := s.ledger().Load(t.Handle)
	if e != nil {
		return "", e
	}
	if t.Step == "" {
		return ledger.CaptainName(r), nil
	}
	for i := len(r.State.Attempts) - 1; i >= 0; i-- {
		if r.State.Attempts[i].Step == t.Step {
			return r.State.Attempts[i].Agent, nil
		}
	}
	return "", nil
}

func copyFor(v runs.AgentView) string {
	if v.Action == runs.ActUnavailable || v.Action == runs.ActRemote || v.Action == runs.ActTab {
		return v.Command
	}
	return ""
}

func agentFlash(v runs.AgentView) string {
	switch v.Action {
	case runs.ActFocused:
		return v.Actor + ": focused"
	case runs.ActMaximized:
		return v.Actor + ": maximized"
	case runs.ActRevived:
		if v.Worktree != "" {
			return fmt.Sprintf("%s: revived in a copy of %s at %.7s", v.Actor, v.Step, v.Commit)
		}
		return v.Actor + ": revived"
	case runs.ActTranscript:
		return v.Actor + " can't resume: showing its transcript"
	case runs.ActReseated:
		return v.Actor + ": seated again in its tab"
	case runs.ActTab:
		return v.Actor + " ended: tab opened, not resumed · copied: " + v.Command
	case runs.ActFollowing:
		return v.Actor + " runs headless: following its log"
	case runs.ActRemote:
		return fmt.Sprintf("%s runs on %s · copied: %s", v.Actor, v.Machine, v.Command)
	}
	if v.Command != "" {
		return v.Reason + " · copied: " + v.Command
	}
	return v.Reason
}

func (c holotableAgents) remote(s *app, v runs.AgentView, acting, from string) holotable.AgentResult {
	fallback := holotable.AgentResult{Flash: agentFlash(v) + from, Copy: v.Command}
	argv := []string{"ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", v.Machine, "mission", "open", "--actor", v.Actor, "--json"}
	if p := runs.Profile(acting); p != "" {
		argv = append(argv, "--as", p)
	}
	out, e := runQuiet(s, argv)
	var reply struct {
		OK   bool           `json:"ok"`
		Data runs.AgentView `json:"data"`
	}
	if e != nil || json.Unmarshal(out, &reply) != nil || !reply.OK || reply.Data.Action == runs.ActUnavailable || reply.Data.Session == "" {
		return fallback
	}
	there := reply.Data
	flash := fmt.Sprintf("%s on %s: %s there", v.Actor, v.Machine, agentFlash(there))
	if _, e := runQuiet(s, []string{"rex", "-S", "ssh://" + v.Machine, "do", "session.select", "session_id=" + there.Session, "window_id=" + there.Window}); e != nil {
		flash += " · switch to " + v.Machine + "'s Rex session to see it"
	}
	return holotable.AgentResult{Flash: flash + from}
}

func runQuiet(s *app, argv []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), remoteOpenTimeout)
	defer cancel()
	var out bytes.Buffer
	p, e := s.Procs.Start(ctx, proc.Spec{Argv: argv, Stdout: &out, Stderr: &bytes.Buffer{}})
	if e != nil {
		return nil, e
	}
	if e := p.Wait(); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}
