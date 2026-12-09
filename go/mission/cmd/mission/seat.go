package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type seat interface {
	mux() string
	sessions() (map[string]string, error)
	ensureSession(label, window, cwd string) (string, error)
	window(sessionID, label string) (seatWindow, error)
	focus(sessionID, windowID string) error
	clear(sessionID, windowID string) error
	place(p Plan, sessionID string) (seatIdentity, error)
}

type seatWindow struct {
	Window string
	Block  string
	Live   bool
}

type seatIdentity struct {
	Window      string
	Pane        string
	SessionFile string
}

func seatFor(mux string) (seat, error) {
	switch mux {
	case "rex":
		return rexSeat{}, nil
	}
	return nil, mission.Problem("mux_unsupported", "deploy seats one plan in rex; --mux %q is not rex", mux)
}

var (
	seatPoll      = 100 * time.Millisecond
	seatStartWait = 10 * time.Second
)

func seatExecLine(p Plan, identity ...string) string {
	argv := append(append([]string{}, p.CaptainArgv...), p.CaptainBrief)
	parts := []string{"exec", "env"}
	for _, kv := range identity {
		parts = append(parts, shellQuote(kv))
	}
	parts = append(parts, shellQuote("PI_SUBAGENT_CWD="+p.Cwd))
	for _, a := range argv {
		parts = append(parts, shellQuote(a))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func loginShell() string {
	if sh := os.Getenv("SHELL"); filepath.IsAbs(sh) {
		if st, e := os.Stat(sh); e == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return sh
		}
	}
	return "/bin/sh"
}

func captainStarted(fg map[string]any, shell string) bool {
	if isPiProcess(fg) {
		return true
	}
	for _, name := range []string{text(fg["name"]), text(fg["argv0"])} {
		if name != "" && filepath.Base(name) != shell {
			return true
		}
	}
	return false
}

func isPiProcess(proc map[string]any) bool {
	if text(proc["name"]) == "pi" {
		return true
	}
	argv0 := text(proc["argv0"])
	if argv0 == "" {
		argv0 = text(proc["path"])
	}
	return argv0 != "" && filepath.Base(argv0) == "pi"
}

func foregroundName(fg map[string]any) string {
	name, argv0 := text(fg["name"]), text(fg["argv0"])
	switch {
	case name != "" && argv0 != "":
		return fmt.Sprintf("%q (%s)", name, argv0)
	case name != "":
		return fmt.Sprintf("%q", name)
	case argv0 != "":
		return fmt.Sprintf("%q", argv0)
	}
	return "no foreground process"
}

func text(v any) string {
	s, _ := v.(string)
	return s
}
