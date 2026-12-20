package ledger

import (
	"os"
	"path/filepath"
	"strings"
)

func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func ShellWords(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = ShellQuote(w)
	}
	return out
}

func StateEnv(vault string) []string {
	env := []string{"MISSION_VAULT=" + vault}
	if bus := os.Getenv("MISSION_BUS"); bus != "" {
		if abs, e := filepath.Abs(bus); e == nil && !strings.Contains(bus, "://") {
			bus = abs
		}
		env = append(env, "MISSION_BUS="+bus)
	}
	return env
}
