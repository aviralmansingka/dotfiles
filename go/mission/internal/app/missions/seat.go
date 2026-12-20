package missions

import (
	"os"
	"path/filepath"
	"strings"
)

func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (s *App) stateEnv() []string {
	env := []string{"MISSION_VAULT=" + s.Files.VaultPath()}
	if bus := os.Getenv("MISSION_BUS"); bus != "" {
		if abs, e := filepath.Abs(bus); e == nil && !strings.Contains(bus, "://") {
			bus = abs
		}
		env = append(env, "MISSION_BUS="+bus)
	}
	return env
}

func shellWords(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = ShellQuote(w)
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
