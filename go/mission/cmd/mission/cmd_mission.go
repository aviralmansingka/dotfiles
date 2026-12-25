package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/ledger"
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
	return s.views().BoardRecord(a.At(1))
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
	repo, slug, e := mission.SplitHandle(h)
	if e != nil {
		return nil, e
	}
	m := mission.Mission{Repo: repo, Slug: slug, Kind: "research"}
	body, e := statefs.ParseMarkdown(b, &m)
	if e != nil {
		return nil, e
	}
	m.Repo, m.Slug, m.Body = repo, slug, body
	for _, warning := range mission.DeprecationWarnings(m) {
		fmt.Fprintln(os.Stderr, "warning: "+warning)
	}
	return s.definer().Define(h, m, a.Get("revision"))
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
	action := mission.Action(cmd)
	switch cmd {
	case "run", "attach", "workspace", "release", "heartbeat":
		action = "claim"
	case "verify":
		action = "complete"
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
