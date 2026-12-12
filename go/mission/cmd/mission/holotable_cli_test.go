package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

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
		{"aviral", "unknown_actor", "no role", []string{"holotable", "--as", "a/b"}},
		{"aviral", "usage", "takes no arguments", []string{"holo", "general"}},
		{"aviral", "usage", "unknown option --demo", []string{"read", "--demo"}},
		{"aviral", "usage", "holotable does not take --handle", []string{"holotable", "--handle", "m-1"}},
		{"aviral", "usage", "requires a terminal", []string{"holo", "--vault", "/tmp/v"}},
		{"aviral", "usage", "holotable does not take --vault", []string{"holo", "--vault", "/tmp/v", "--demo"}},
		{"aviral", "usage", "holotable does not take --json", []string{"holotable", "--json"}},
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
	// MISSION_DEMO_BUS names a new store for --demo; an existing one is refused.
	existing := filepath.Join(t.TempDir(), "bus.db")
	if err := os.WriteFile(existing, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MISSION_DEMO_BUS", existing)
	var code int
	out := captureStdout(t, func() { code = execute([]string{"holotable", "--demo"}) })
	if code == 0 || !strings.Contains(out, "already exists; --demo seeds only a new store") {
		t.Fatalf("an existing MISSION_DEMO_BUS was not refused: exit %d\n%s", code, out)
	}
	t.Setenv("MISSION_DEMO_BUS", filepath.Join(t.TempDir(), "new.db"))
	out = captureStdout(t, func() { code = execute([]string{"holotable", "--demo"}) })
	if !strings.Contains(out, "requires a terminal") {
		t.Fatalf("a new MISSION_DEMO_BUS was refused: %s", out)
	}
	t.Setenv("MISSION_DEMO_BUS", "")

	help := captureStdout(t, func() { execute([]string{"help"}) })
	if !strings.Contains(help, "mission holotable [--as PROFILE] [--vault PATH | --demo]") {
		t.Fatal("mission help does not list holotable")
	}
	for _, want := range []string{"Inbox, Tags, Board", "U toggles", "1–7", "decision/failure/checkpoint", "M marks all inbox entries", "f toggles follow", "notifications.bell", ".osc9"} {
		if !strings.Contains(help, want) {
			t.Fatalf("holotable help lacks %q", want)
		}
	}
}

func TestHolotableLiveBoard(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, err := sqlitebus.Open(t.Context(), filepath.Join(home, "bus.db"))
	must(t, err)
	defer s.Close()
	for _, c := range []struct {
		env, want string
		argv      []string
	}{
		{"", "vault", []string{"holotable"}},
		{"~/env", "env", []string{"holo"}},
		{"~/env", "flag", []string{"holotable", "--vault", "~/flag"}},
	} {
		t.Setenv("MISSION_VAULT", c.env)
		a, err := platform.ParseArgs(c.argv)
		must(t, err)
		src, err := liveBoard(a, s)
		must(t, err)
		want := filepath.Join(home, c.want)
		if src.Vault.VaultPath() != want || src.Tracker != src.Vault || src.Bus != s || src.Now == nil {
			t.Fatalf("mission %v: wrong board source: %+v, vault %q", c.argv, src, src.Vault.VaultPath())
		}
		rows, err := src.List(t.Context(), holotable.BoardFilter{})
		must(t, err)
		if _, err := os.Stat(want); !os.IsNotExist(err) || len(rows) != 0 {
			t.Fatalf("expected an empty board without creating %s: %v, %v", want, rows, err)
		}
	}
}

func TestRenames(t *testing.T) {
	help := captureStdout(t, func() { execute([]string{"holotable", "--help"}) })
	for _, old := range []string{"Tasks", "Threads", "prototype", "Only --demo supplies steps"} {
		if strings.Contains(help, old) {
			t.Errorf("holotable --help still says %q", old)
		}
	}
	for _, want := range []string{"Inbox, Tags, Board", "Board (gb)", "Tags (gt)", "$MISSION_VAULT", "group:blocked"} {
		if !strings.Contains(help, want) {
			t.Errorf("holotable --help lacks %q", want)
		}
	}
}

// TestHolotableSidebarShowsTheBusIdentity resolves the identity exactly as
// cmdHolotable does and checks the sidebar's header shows it, badge and
// profile: MISSION_ACTOR, then --as overriding it.
func TestHolotableSidebarShowsTheBusIdentity(t *testing.T) {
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
		// The badge is a round pill, its ends U+E0B6 and U+E0B4.
		{[]string{"holotable"}, "│ \ue0b6CAP\ue0b4 captain-holotable-c"},
		{[]string{"holo", "--as", "trooper-holotable-2"}, "│ \ue0b6T02\ue0b4 trooper-holotable-2 "},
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
		m.Update(tea.WindowSizeMsg{Width: 160, Height: 30})
		rows := strings.Split(ansi.Strip(m.Render()), "\n")
		if who := rows[2]; !strings.HasPrefix(who, c.want) {
			t.Fatalf("mission %v: the sidebar's identity row %q lacks %q", c.argv, who, c.want)
		}
	}
}

// TestHolotableSignalCleansUp checks the demo's signal trap: a hang-up stops
// the program, and when the program does not wind down within the grace
// period, the trap removes the demo store and exits with 128+signal. When the
// program does wind down, the trap leaves the cleanup to it.
func TestHolotableSignalCleansUp(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT} {
		demo := filepath.Join(t.TempDir(), "holotable-demo")
		if err := os.Mkdir(demo, 0o700); err != nil {
			t.Fatal(err)
		}
		stopped := make(chan struct{})
		exited := make(chan int, 1)
		signalled, release := trapSignals(func() { close(stopped) }, func() { os.RemoveAll(demo) },
			50*time.Millisecond, func(code int) { exited <- code }, sig)
		if signalled() {
			t.Fatal("signalled before any signal")
		}
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		select {
		case <-stopped:
		case <-time.After(2 * time.Second):
			t.Fatalf("%v did not stop the program", sig)
		}
		select {
		case code := <-exited:
			if code != 128+int(sig) {
				t.Fatalf("%v: exit %d", sig, code)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%v: the trap did not exit after the grace period", sig)
		}
		if _, err := os.Stat(demo); !os.IsNotExist(err) || !signalled() {
			t.Fatalf("%v: demo dir left behind (%v) or signal not reported", sig, err)
		}
		release()
	}

	// A program that winds down in time keeps its own cleanup.
	called := false
	stopped := make(chan struct{})
	_, release := trapSignals(func() { close(stopped) }, func() { called = true }, time.Second,
		func(int) { t.Error("exit after release") }, syscall.SIGHUP)
	syscall.Kill(os.Getpid(), syscall.SIGHUP)
	<-stopped
	release()
	time.Sleep(1200 * time.Millisecond)
	if called {
		t.Fatal("the trap cleaned up after the program wound down")
	}
}

// The demo always writes its fold state beside the demo store, even when
// MISSION_HOLOTABLE_STATE points at the user's real state file.
func TestDemoStateNeverTheUsersFile(t *testing.T) {
	users := filepath.Join(t.TempDir(), "real-holotable.json")
	t.Setenv(holotable.StateEnv, users)
	t.Setenv("MISSION_BUS", "")
	cleanup, err := setupDemo("")
	if err != nil {
		t.Fatal(err)
	}
	bus := os.Getenv("MISSION_BUS")
	if got := os.Getenv(holotable.StateEnv); got == users || got != bus+".holotable.json" {
		t.Fatalf("demo state %q with bus %q; the user's file is %q", got, bus, users)
	}
	cleanup()
	if _, err := os.Stat(filepath.Dir(bus)); !os.IsNotExist(err) {
		t.Fatal("cleanup left the temporary demo dir")
	}
	kept := filepath.Join(t.TempDir(), "demo.db")
	t.Setenv(holotable.StateEnv, users)
	if _, err := setupDemo(kept); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("MISSION_BUS") != kept || os.Getenv(holotable.StateEnv) != kept+".holotable.json" {
		t.Fatalf("MISSION_DEMO_BUS: bus %q, state %q", os.Getenv("MISSION_BUS"), os.Getenv(holotable.StateEnv))
	}
}
