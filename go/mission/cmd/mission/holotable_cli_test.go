package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// TestHolotableCommandWiring checks the dispatch: holotable and holo accept
// --demo and --as, check the identity the bus CLI uses, and refuse to run
// without a terminal rather than touching any store.
func TestHolotableCommandWiring(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	cases := []struct {
		user, code, want string
		argv             []string
	}{
		{"aviral", "usage", "requires a terminal", []string{"holotable", "--demo"}},
		{"aviral", "usage", "requires a terminal", []string{"holo", "--as", "captain-holotable-comms"}},
		{"aviral", "usage", "invalid actor", []string{"holotable", "--as", "a/b"}},
		{"aviral", "usage", "takes no arguments", []string{"holo", "general"}},
		{"aviral", "usage", "unknown option --demo", []string{"read", "--demo"}},
	}
	for _, c := range cases {
		t.Setenv("USER", c.user)
		var code int
		out := captureStdout(t, func() { code = execute(c.argv) })
		var env busEnvelope
		if err := json.Unmarshal([]byte(out), &env); err != nil {
			t.Fatalf("mission %v: %v\n%s", c.argv, err, out)
		}
		if code == 0 || env.Error.Code != c.code || !strings.Contains(env.Error.Message, c.want) {
			t.Fatalf("mission %v: exit %d, %s: %s; want %s containing %q", c.argv, code, env.Error.Code, env.Error.Message, c.code, c.want)
		}
	}
	help := captureStdout(t, func() { execute([]string{"help"}) })
	if !strings.Contains(help, "mission holotable [--as PROFILE] [--demo]") {
		t.Fatal("mission help does not list holotable")
	}
}
