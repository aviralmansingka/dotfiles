package main

import (
	"os"
	"strings"

	"github.com/charmbracelet/x/term"

	"mission.local/prototype/internal/domain/mission"
)

type Args struct {
	Pos, Command []string
	Flags        map[string][]string
}

func parseArgs(argv []string) (Args, error) {
	a := Args{Flags: map[string][]string{}}
	booleans := map[string]bool{"json": true, "stdin": true, "color": true, "no-color": true, "help": true}
	booleans["quiescent"] = true
	booleans["force"] = true
	booleans["list"] = true
	booleans["multi"] = true
	booleans["take"] = true
	booleans["headless"] = true
	booleans["fresh"] = true
	booleans["here"] = true
	booleans["go"] = true
	booleans["record"] = true
	booleans["resume"] = true
	booleans["tagged"] = true
	booleans["once"] = true
	booleans["running"] = true
	booleans["dry-run"] = true
	booleans["include-active"] = true
	booleans["finished"] = true
	values := map[string]bool{"vault": true, "state-dir": true, "checkout": true, "remote": true, "step": true, "id": true, "kind": true, "repo": true, "agent": true, "session-id": true, "session-file": true, "cwd": true, "attempt": true, "event-id": true, "tool": true, "message": true, "note": true, "actor": true, "revision": true, "view": true, "width": true, "height": true, "model": true, "pane": true, "workspace": true, "filter": true}
	values["handle"] = true
	values["file"] = true
	values["harness"] = true
	values["pid"] = true
	values["state"] = true
	values["on"] = true
	values["text"] = true
	values["as"] = true
	for _, k := range []string{"instructions", "acceptance", "checks", "output"} {
		values[k] = true
	}
	for _, k := range []string{"base", "root", "status", "summary", "next", "blocker", "evidence"} {
		values[k] = true
	}
	for i := 0; i < len(argv); i++ {
		v := argv[i]
		if v == "--" {
			a.Command = argv[i+1:]
			break
		}
		if !strings.HasPrefix(v, "--") {
			a.Pos = append(a.Pos, v)
			continue
		}
		k, val, eq := strings.Cut(strings.TrimPrefix(v, "--"), "=")
		busValue, busSwitch := busOption(a.At(0), k)
		if booleans[k] || busSwitch {
			if eq && val != "true" {
				return a, mission.Problem("usage", "--%s is a switch", k)
			}
			a.Flags[k] = []string{"true"}
			continue
		}
		if !values[k] && !busValue {
			return a, mission.Problem("usage", "unknown option --%s", k)
		}
		if !eq {
			if i+1 >= len(argv) {
				return a, mission.Problem("usage", "--%s needs a value", k)
			}
			i++
			val = argv[i]
		}
		a.Flags[k] = append(a.Flags[k], val)
	}
	return a, nil
}

func (a Args) Get(k string) string {
	v := a.Flags[k]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}

func (a Args) Has(k string) bool { return a.Get(k) != "" }

func (a Args) At(i int) string {
	if i >= len(a.Pos) {
		return ""
	}
	return a.Pos[i]
}

func busOption(verb, key string) (value, isSwitch bool) {
	switch verb {
	case "propose":
		return key == "title" || key == "edit", false
	case "define":
		return key == "source", false
	case "memory":
		return key == "source" || key == "project" || key == "replaces", key == "decision" || key == "everywhere"
	case "migrate":
		return key == "only", false
	case "project":
		return key == "label", false
	case "repo":
		return key == "tracker" || key == "github-repo" || key == "linear-team" || key == "linear-state" || key == "read-only", false
	case "complete", "fail":
		return key == "brief", false
	case "reopen", "import":
		return key == "from" || verb == "reopen" && key == "source", false
	case "accept", "retry", "stop", "resume", "unpark", "cancel":
		return key == "source", false
	case "answer":
		return key == "source" || key == "pick", false
	case "doctor":
		return key == "wait", false
	case "captain":
		return key == "sortie", false
	case "park":
		return key == "check-every", false
	case "ask":
		return key == "option" || key == "recommend" || key == "to" || key == "idempotency-key", false
	case "delegate":
		return key == "source" || key == "to" || key == "target" || key == "mission" || key == "pr" || key == "project", key == "running"
	case "start":
		return key == "source" || key == "mission" || key == "ticket", false
	case "post", "reply":
		return key == "file" || key == "label" || key == "idempotency-key" || key == "evidence" || key == "attach", false
	case "edit":
		return key == "file" || key == "if-revision", false
	case "react":
		return false, key == "remove"
	case "typing":
		return key == "thread", false
	case "revive":
		return key == "project", false
	case "label":
		return false, key == "off"
	case "read":
		switch key {
		case "re", "by", "label", "text", "after", "before", "limit", "last":
			return true, false
		case "mark":
			return false, true
		}
	case "channels":
		return false, key == "private"
	case "tail":
		switch key {
		case "re", "by", "label", "text", "after", "last":
			return true, false
		}
	case "wait":
		switch key {
		case "re", "by", "label", "text", "after", "timeout":
			return true, false
		}
	case "holotable", "holo":
		return false, key == "demo" || key == "no-unfurl"
	case "schedule":
		switch key {
		case "in", "at", "every", "until", "for", "times", "label":
			return true, false
		}
	case "schedules":
		return false, key == "all"
	case "search":
		switch key {
		case "channel", "from", "before", "after", "has", "limit":
			return true, false
		case "has:file", "has:link":
			return false, true
		}
	case "presence":
		return key == "ttl", key == "off"
	case "dispatch":
		return key == "config", key == "once"
	case "usage":
		return key == "since" || key == "actor" || key == "mission" || key == "limit", false
	case "serve":
		return key == "listen", false
	case "inbox", "tags":
		switch key {
		case "reason", "wait", "after", "limit", "through", "until", "for":
			return true, false
		case "unread", "snoozed", "done", "off", "undo":
			return false, true
		}
	}
	return false, false
}

func terminal() bool { return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) }
