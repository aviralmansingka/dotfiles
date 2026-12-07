package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ui/holotable"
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

// TestHolotableStatusBarShowsTheBusIdentity resolves the identity exactly as
// cmdHolotable does and checks the status bar shows it: MISSION_ACTOR, then
// --as overriding it.
func TestHolotableStatusBarShowsTheBusIdentity(t *testing.T) {
	s, err := sqlitebus.Open(context.Background(), filepath.Join(t.TempDir(), "bus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t.Setenv("USER", "aviral")
	t.Setenv("MISSION_ACTOR", "captain-holotable-comms")
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"holotable"}, "as aviral/captain-holotable-comms"},
		{[]string{"holo", "--as", "trooper-holotable-2"}, "as aviral/trooper-holotable-2"},
	} {
		a, err := platform.ParseArgs(c.argv)
		if err != nil {
			t.Fatal(err)
		}
		actor, err := busActor(busProfile(a))
		if err != nil {
			t.Fatal(err)
		}
		m := holotable.New(context.Background(), s, actor)
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		rows := strings.Split(ansi.Strip(m.Render()), "\n")
		if status := rows[len(rows)-1]; !strings.Contains(status, c.want) {
			t.Fatalf("mission %v: status bar %q lacks %q", c.argv, status, c.want)
		}
	}
}
