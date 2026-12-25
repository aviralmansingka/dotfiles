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

func KeyedBus() bool {
	loc := os.Getenv("MISSION_BUS")
	return strings.HasPrefix(loc, "postgres") || loc != "" && !strings.Contains(loc, "://") && os.Getenv("MISSION_R2_BUCKET") != ""
}

func StateEnv(state string) []string {
	env := []string{"MISSION_STATE=" + state}
	if bus := os.Getenv("MISSION_BUS"); bus != "" && !KeyedBus() {
		if abs, e := filepath.Abs(bus); e == nil && !strings.Contains(bus, "://") {
			bus = abs
		}
		env = append(env, "MISSION_BUS="+bus)
	}
	if user := os.Getenv("MISSION_USER"); user != "" {
		env = append(env, "MISSION_USER="+user)
	}
	return env
}
