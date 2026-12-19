package main

import (
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/pgbus"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (s *App) stateEnv() []string {
	env := []string{"MISSION_VAULT=" + s.Repo.VaultPath()}
	if bus := os.Getenv("MISSION_BUS"); bus != "" {
		if abs, e := filepath.Abs(bus); e == nil && !httpbus.IsURL(bus) && !pgbus.IsURL(bus) {
			bus = abs
		}
		env = append(env, "MISSION_BUS="+bus)
	}
	return env
}

func shellWords(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = shellQuote(w)
	}
	return out
}

func loginShell() string {
	if sh := os.Getenv("SHELL"); filepath.IsAbs(sh) {
		if st, e := os.Stat(sh); e == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return sh
		}
	}
	return "/bin/sh"
}

func text(v any) string {
	s, _ := v.(string)
	return s
}
