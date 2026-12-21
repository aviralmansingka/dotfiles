package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

func TestHolotableBordersAlignInTmux(t *testing.T) {
	if os.Getenv("HOLOTABLE_TMUX_CHECK") != "1" {
		t.Skip("launches a live tmux session; set HOLOTABLE_TMUX_CHECK=1 to run")
	}
	tmuxBin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	dir := t.TempDir()
	var wide []string
	for cp := 0xE0A0; cp <= 0xE0D7; cp++ {
		wide = append(wide, fmt.Sprintf("U+%04X=2", cp))
	}
	conf := filepath.Join(dir, "tmux.conf")
	if err := os.WriteFile(conf, []byte(`set -gq codepoint-widths "`+strings.Join(wide, ",")+`"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	argv, _ := json.Marshal([]string{"holotable", "--demo"})
	socket := "holotable-" + filepath.Base(dir)
	tmux := func(args ...string) (string, error) {
		cmd := exec.Command(tmuxBin, append([]string{"-L", socket, "-f", conf}, args...)...)
		cmd.Env = append(os.Environ(), "LANG=C.UTF-8", "TMUX=")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	inner := fmt.Sprintf("env %s='%s' USER=aviral MISSION_ACTOR= HOME=%s XDG_STATE_HOME=%s %s; sleep 60",
		helperArgv, argv, dir, dir, os.Args[0])
	if out, err := tmux("-u", "new-session", "-d", "-s", "h", "-x", "160", "-y", "45", inner); err != nil {
		t.Fatalf("tmux new-session: %v\n%s", err, out)
	}
	t.Cleanup(func() { tmux("kill-server") })

	var rows []string
	last := ""
	deadline := time.Now().Add(15 * time.Second)
	for {
		out, err := tmux("capture-pane", "-p", "-t", "h")
		if err != nil {
			t.Fatalf("tmux capture-pane: %v\n%s", err, out)
		}
		rows = strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if out == last && strings.Contains(out, "# general") && strings.Contains(out, "? help") {
			break
		}
		last = out
		if time.Now().After(deadline) {
			t.Fatalf("holotable did not draw in tmux:\n%s", out)
		}
		time.Sleep(200 * time.Millisecond)
	}
	want := borderColumn(rows[0])
	if want <= 0 {
		t.Fatalf("no sidebar border on row 0:\n%s", strings.Join(rows, "\n"))
	}
	for i, row := range rows {
		if w := ansi.StringWidth(strings.TrimRight(row, " ")); w > 160 {
			t.Errorf("row %d holds %d columns of glyphs in a 160-column pane: %q", i, w, row)
		}
		if got := borderColumn(row); got != want {
			t.Errorf("row %d: sidebar border at column %d, row 0 has it at %d: %q", i, got, want, row)
		}
	}
}

func borderColumn(row string) int {
	col := 0
	for _, r := range row {
		if col > 0 && strings.ContainsRune("│╮┤╯", r) {
			return col
		}
		col += ansi.StringWidth(string(r))
	}
	return -1
}

func TestHolotableOOutsideRexCopiesTheOpenCommandInTmux(t *testing.T) {
	if os.Getenv("HOLOTABLE_TMUX_CHECK") != "1" {
		t.Skip("launches a live tmux session; set HOLOTABLE_TMUX_CHECK=1 to run")
	}
	tmuxBin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	d := newOpenDesk(t)
	dir := t.TempDir()
	busPath := filepath.Join(dir, "bus.db")
	t.Setenv("MISSION_BUS", busPath)
	b, err := openBus(t.Context())
	must(t, err)
	must(t, b.CreateChannel(t.Context(), "m/"+d.h, false, "aviral"))
	_, err = b.Post(t.Context(), bus.PostInput{Channel: "m/" + d.h, Author: "aviral/" + openTrooper, Reserved: true, Text: "S01 done: tests green"})
	must(t, err)
	b.Close()
	argv, _ := json.Marshal([]string{"holotable"})
	socket := "holotable-o-" + filepath.Base(dir)
	tmux := func(args ...string) (string, error) {
		cmd := exec.Command(tmuxBin, append([]string{"-L", socket, "-f", "/dev/null"}, args...)...)
		cmd.Env = append(os.Environ(), "LANG=C.UTF-8", "TMUX=")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	inner := fmt.Sprintf("env -u REX_BLOCK -u REX_SESSION %s='%s' USER=aviral MISSION_ACTOR= MISSION_BUS=%s MISSION_VAULT=%s HOME=%s XDG_STATE_HOME=%s %s; sleep 60",
		helperArgv, argv, busPath, d.s.Store.VaultPath(), dir, dir, os.Args[0])
	if out, err := tmux("-u", "new-session", "-d", "-s", "h", "-x", "140", "-y", "30", inner); err != nil {
		t.Fatalf("tmux new-session: %v\n%s", err, out)
	}
	t.Cleanup(func() { tmux("kill-server") })
	screen := func(want string) string {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			out, err := tmux("capture-pane", "-p", "-t", "h")
			if err != nil {
				t.Fatalf("tmux capture-pane: %v\n%s", err, out)
			}
			if strings.Contains(out, want) {
				return out
			}
			if time.Now().After(deadline) {
				t.Fatalf("waiting for %q:\n%s", want, out)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	screen("? help")
	tmux("send-keys", "-t", "h", "C-k")
	tmux("send-keys", "-t", "h", "-l", "test-mission")
	tmux("send-keys", "-t", "h", "Enter")
	screen("S01 done: tests green")
	tmux("send-keys", "-t", "h", "-l", "GO")
	out := screen("not in Rex · copied: mission open --actor " + openTrooper)
	t.Logf("holotable after O:\n%s", out)
}
