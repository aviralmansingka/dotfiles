package platform

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

// Args holds one parsed command line.
type Args struct {
	Pos, Command []string
	Flags        map[string][]string
}

// ParseArgs turns one argument vector into Args.
func ParseArgs(argv []string) (Args, error) {
	a := Args{Flags: map[string][]string{}}
	booleans := map[string]bool{"json": true, "human": true, "stdin": true, "color": true, "no-color": true, "help": true, "reset": true}
	booleans["quiescent"] = true
	booleans["release"] = true
	booleans["ack"] = true
	booleans["force"] = true
	booleans["list"] = true
	booleans["owner"] = true
	booleans["take"] = true
	booleans["headless"] = true
	booleans["fresh"] = true
	booleans["here"] = true
	booleans["go"] = true
	values := map[string]bool{"vault": true, "checkout": true, "remote": true, "title": true, "goal": true, "step": true, "checkpoint": true, "kind": true, "from": true, "repo": true, "agent": true, "session-id": true, "session-file": true, "cwd": true, "attempt": true, "token": true, "event-id": true, "tool": true, "message": true, "note": true, "id": true, "decision": true, "actor": true, "revision": true, "view": true, "width": true, "height": true, "model": true, "pane": true, "workspace": true, "filter": true}
	values["handle"] = true
	values["file"] = true
	values["harness"] = true
	values["pid"] = true
	values["state"] = true
	values["text"] = true
	values["as"] = true
	for _, k := range []string{"instructions", "acceptance", "checks", "output"} {
		values[k] = true
	}
	for _, k := range []string{"base", "root", "status", "summary", "next", "blocker", "evidence", "launch-id", "mux"} {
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
		// Bus options are scoped to their verbs; they do not change the options
		// accepted by existing mission commands.
		busValue, busSwitch := BusOption(a.At(0), k)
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

// Get returns the last value of one flag.
func (a Args) Get(k string) string {
	v := a.Flags[k]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}

// Has reports whether one flag carries a value.
func (a Args) Has(k string) bool { return a.Get(k) != "" }

// At returns one positional argument.
func (a Args) At(i int) string {
	if i >= len(a.Pos) {
		return ""
	}
	return a.Pos[i]
}

// BusOption reports whether a bus verb takes --key as a value option or as a
// switch. Global options (--as, --json, --help) are accepted by every verb and
// are not listed here. A subcommand can narrow this set further.
func BusOption(verb, key string) (value, isSwitch bool) {
	switch verb {
	case "post", "reply":
		return key == "file" || key == "label" || key == "idempotency-key", false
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
	case "inbox":
		switch key {
		case "reason", "wait", "after", "limit", "through":
			return true, false
		case "unread":
			return false, true
		}
	}
	return false, false
}
