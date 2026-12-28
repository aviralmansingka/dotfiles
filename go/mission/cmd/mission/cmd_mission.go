package main

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"mission.local/prototype/internal/app/delegate"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/proposals"
	"mission.local/prototype/internal/domain/mission"
)

var stepIDPattern = regexp.MustCompile(`^[SC][0-9]{2,}$`)

func stepArgs(a Args) (handle, step string, rest []string) {
	p := []string{}
	if len(a.Pos) > 1 {
		p = a.Pos[1:]
	}
	handle = os.Getenv("MISSION_HANDLE")
	switch {
	case len(p) > 0 && strings.Count(p[0], "/") == 2:
		i := strings.LastIndex(p[0], "/")
		return p[0][:i], p[0][i+1:], p[1:]
	case len(p) > 0 && strings.Contains(p[0], "/"):
		handle, p = p[0], p[1:]
	}
	if len(p) > 0 && stepIDPattern.MatchString(p[0]) {
		return handle, p[0], p[1:]
	}
	return handle, "", p
}

func cmdBoard(a Args, s *app) (any, error) {
	if !a.Has("record") {
		return s.views().Board(a.At(1), a.Get("state"))
	}
	return s.views().BoardRecord(a.At(1), a.Get("attempt"))
}

func cmdDefine(a Args, s *app) (any, error) {
	h := a.At(1)
	file := a.Get("file")
	if h == "" || file == "" {
		return nil, mission.Problem("usage", "define needs a handle and a brief: mission define REPO/SLUG --file brief.md")
	}
	b, e := os.ReadFile(file)
	if e != nil {
		return nil, e
	}
	m, e := s.definer().Read(h, b)
	if e != nil {
		return nil, e
	}
	for _, warning := range mission.DeprecationWarnings(m) {
		fmt.Fprintln(os.Stderr, "warning: "+warning)
	}
	sources, e := messageIDs(a.Flags["source"])
	if e != nil {
		return nil, e
	}
	if len(sources) == 0 {
		return s.definer().Define(h, m, a.Get("revision"))
	}
	sender, e := ledger.Actor(busProfile(a))
	if e != nil {
		return nil, e
	}
	store, e := s.Bus()
	if e != nil {
		return nil, e
	}
	d := &delegate.RequestDefiner{Ledger: s.ledger(), Store: store, Definer: s.definer()}
	return d.Define(context.Background(), delegate.DefineInput{Handle: h, Mission: m, Revision: a.Get("revision"), Sender: sender, Sources: sources})
}

func messageIDs(raw []string) ([]int64, error) {
	var out []int64
	for _, v := range raw {
		id, e := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64)
		if e != nil || id <= 0 {
			return nil, mission.Problem("usage", "--source must be a message id")
		}
		out = append(out, id)
	}
	return out, nil
}

func cmdPropose(a Args, s *app) (any, error) {
	h, file, out := a.At(1), a.Get("file"), a.Get("output")
	if h == "" || (file == "") == (out == "") {
		return nil, mission.Problem("usage", "propose needs a brief: mission propose REPO/SLUG --file brief.md --title TITLE --note WHY, or --output brief.md to write the current one")
	}
	if out != "" {
		b, e := s.definer().Brief(h)
		if e != nil {
			return nil, e
		}
		return map[string]string{"handle": h, "brief": out}, os.WriteFile(out, b, 0o600)
	}
	b, e := os.ReadFile(file)
	if e != nil {
		return nil, e
	}
	actor, e := ledger.Actor(busProfile(a))
	if e != nil {
		return nil, e
	}
	n := 0
	if v := a.Get("edit"); v != "" {
		if n, e = strconv.Atoi(v); e != nil || n < 1 {
			return nil, mission.Problem("usage", "--edit must be the number of the edit to revise")
		}
	}
	return s.proposals().Propose(context.Background(), h, proposals.Draft{Brief: b, Title: a.Get("title"), Note: a.Get("note"), Edit: n, Author: actor})
}

func cmdOpen(a Args, s *app) (any, error) {
	if a.Get("actor") != "" {
		return cmdOpenActor(a, s)
	}
	h, step, rest := stepArgs(a)
	run := ""
	if len(rest) > 0 {
		run = rest[0]
	}
	return s.opener().Open(h, step, run, a.Has("go"))
}

func cmdAccept(a Args, s *app) (any, error) {
	if a.At(1) == "" || len(a.Pos) > 3 {
		return nil, mission.Problem("usage", "accept needs a mission: mission accept REPO/SLUG [C02] --note TEXT")
	}
	actor, e := ledger.Actor(busProfile(a))
	if e != nil {
		return nil, e
	}
	return s.review().Accept(a.At(1), a.At(2), a.Get("note"), actor)
}

func cmdPullRequest(a Args, s *app) (any, error) {
	h, step, rest := stepArgs(a)
	if h == "" || step != "" || len(rest) != 0 {
		return nil, mission.Problem("usage", "pr needs a mission: mission pr REPO/SLUG")
	}
	return s.shipper().Open(h)
}

func authorize(cmd string, a Args) error {
	profile := busProfile(a)
	role, e := mission.RoleOf(profile)
	if e != nil {
		return e
	}
	if isBusCommand(cmd) {
		return nil
	}
	if cmd == "delegate" || cmd == "report" {
		if role != mission.RoleCommander {
			return mission.Problem("forbidden", "only the commander may %s; you act as %s", map[string]string{"delegate": "delegate a request", "report": "post a report"}[cmd], role)
		}
		return nil
	}
	if cmd == "start" && role == mission.RoleCommander {
		if a.Get("source") == "" {
			return mission.Problem("forbidden", "%s may not %s %s; only the %s may", role, cmd, a.At(1), mission.Who("start"))
		}
		if e := mission.Allow(profile, "start_delegated"); e != nil {
			return e
		}
		return nil
	}
	if action, ok := delegatedAction(cmd, a); ok {
		return mission.Allow(profile, action)
	}
	action := mission.Action(cmd)
	switch cmd {
	case "run", "attach", "workspace", "release", "heartbeat":
		action = "claim"
	case "verify":
		action = "complete"
	case "propose":
		action = "define"
	case "checked":
		action = "park"
	case "progress", "hook", "reply":
		action = "post"
	case "ask":
		if profile == "commander" {
			return nil
		}
		if !a.Has("list") {
			action = "post"
		}
	}
	if _, ok := mission.Permissions[action]; !ok {
		return nil
	}
	if e := mission.Allow(profile, action); e != nil {
		return mission.Problem("forbidden", "%s may not %s %s; only the %s may", role, cmd, a.At(1), mission.Who(action))
	}
	return nil
}
