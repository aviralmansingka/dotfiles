package holotable

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type blinkTicks struct {
	count  int
	period time.Duration
}

func recordBlink(m *Model) *blinkTicks {
	out := &blinkTicks{}
	m.tick = func(d time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		if _, ok := fn(time.Time{}).(blinkMsg); ok {
			out.count++
			out.period = d
		}
		return nil
	}
	return out
}

func enableBlink(m *Model, w, h int) *blinkTicks {
	ticks := recordBlink(m)
	m.motion.off = false
	m.motion.blinkOn = true
	m.motion.blinkTicking = false
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return ticks
}

func blinkCards() *DemoMissions {
	now := time.Now()
	src := NewDemoMissions(now)
	attempt := func(id, model string, active bool) []MissionAttempt {
		return []MissionAttempt{{ID: id, Model: model, Status: "running", Active: active, Started: now.Add(-12*time.Minute - 30*time.Second)}}
	}
	step := func(id, title string, working, active bool) MissionStep {
		return MissionStep{ID: id, Title: title, Status: "running", Live: true, Working: working,
			Harness: "claude", Model: "model-a", Running: "model-a", Budget: 3, Checks: []MissionCheck{{Name: "cmd: true"}},
			Attempts: attempt("run-"+id, "model-a", active)}
	}
	src.cards = []MissionCard{{
		Handle: "dotfiles/blink", Repo: "dotfiles", Title: "Blink test", Lane: LaneRunning, Status: "running",
		Steps: []MissionStep{
			step("S91", "Working one", true, true),
			step("S92", "Steady one", false, true),
			step("S93", "Working two", true, true),
		},
	}}
	return src
}

func rawRow(t *testing.T, frame, needle string) string {
	t.Helper()
	for _, row := range strings.Split(frame, "\n") {
		if strings.Contains(ansi.Strip(row), needle) {
			return row
		}
	}
	t.Fatalf("no row contains %q:\n%s", needle, ansi.Strip(frame))
	return ""
}

func dotTone(m *Model, row, mark string) string {
	claimed := "\x1b[" + fgParams(m.pal.stateClaimed) + "m" + mark
	faint := "\x1b[" + fgParams(m.pal.faint) + "m" + mark
	switch {
	case strings.Contains(row, claimed):
		return "claimed"
	case strings.Contains(row, faint):
		return "faint"
	}
	return "none"
}

func normalizedDots(m *Model, frame string) string {
	claimed := "\x1b[" + fgParams(m.pal.stateClaimed) + "m◉"
	faint := "\x1b[" + fgParams(m.pal.faint) + "m◉"
	plain := "\x1b[38;2;1;1;1m◉"
	for _, mark := range []string{"◉", "▇"} {
		frame = strings.ReplaceAll(frame, strings.TrimSuffix(claimed, "◉")+mark, strings.TrimSuffix(plain, "◉")+mark)
		frame = strings.ReplaceAll(frame, strings.TrimSuffix(faint, "◉")+mark, strings.TrimSuffix(plain, "◉")+mark)
	}
	return frame
}

func TestWorkingStepBlinksOnBoard(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		src := blinkCards()
		m := missionsModel(t, size[0], size[1], src)
		ticks := enableBlink(m, size[0], size[1])
		if ticks.count != 1 || ticks.period != 600*time.Millisecond {
			t.Fatalf("%v: scheduled %d ticks at %v", size, ticks.count, ticks.period)
		}
		before := m.Render()
		for _, id := range []string{"S91", "S93"} {
			if got := dotTone(m, rawRow(t, before, " "+id+" "), "◉"); got != "claimed" {
				t.Fatalf("%v: %s starts %s", size, id, got)
			}
		}
		if got := dotTone(m, rawRow(t, before, " S92 "), "◉"); got != "claimed" {
			t.Fatalf("%v: S92 starts %s", size, got)
		}
		m.Update(blinkMsg{})
		if ticks.count != 2 {
			t.Fatalf("%v: one blink scheduled %d ticks", size, ticks.count)
		}
		after := m.Render()
		for _, id := range []string{"S91", "S93"} {
			if got := dotTone(m, rawRow(t, after, " "+id+" "), "◉"); got != "faint" {
				t.Fatalf("%v: %s is %s after the tick", size, id, got)
			}
		}
		if got := dotTone(m, rawRow(t, after, " S92 "), "◉"); got != "claimed" {
			t.Fatalf("%v: S92 is %s after the tick", size, got)
		}
		if got, want := normalizedDots(m, after), normalizedDots(m, before); got != want {
			t.Fatalf("%v: the frame changed more than the working dots:\n%s\n----\n%s", size, ansi.Strip(before), ansi.Strip(after))
		}
		headingBefore, headingAfter := rawRow(t, before, "RUNNING"), rawRow(t, after, "RUNNING")
		if headingBefore != headingAfter || !strings.Contains(headingBefore, "\x1b["+fgParams(m.pal.stateClaimed)+"m◉") {
			t.Fatalf("%v: the lane heading changed: %q -> %q", size, ansi.Strip(headingBefore), ansi.Strip(headingAfter))
		}
		tallyBefore, tallyAfter := rawRow(t, before, "your call"), rawRow(t, after, "your call")
		if tallyBefore != tallyAfter || !strings.Contains(tallyBefore, "\x1b["+fgParams(m.pal.stateClaimed)+"m◉") {
			t.Fatalf("%v: the tally changed: %q -> %q", size, ansi.Strip(tallyBefore), ansi.Strip(tallyAfter))
		}
		m.Update(blinkMsg{})
		if got := dotTone(m, rawRow(t, m.Render(), " S91 "), "◉"); got != "claimed" {
			t.Fatalf("%v: S91 is %s on the next tick", size, got)
		}
	}
}

func TestWorkingStepBlinksOnMissionPage(t *testing.T) {
	src := blinkCards()
	m := missionsModel(t, 160, 45, src)
	press(m, "enter")
	if _, ok := m.openMission(); !ok {
		t.Fatal("the mission did not open")
	}
	ticks := enableBlink(m, 160, 45)
	if ticks.count != 1 {
		t.Fatalf("scheduled %d ticks", ticks.count)
	}
	before := m.Render()
	if got := dotTone(m, rawRow(t, before, " S91 "), "◉"); got != "claimed" {
		t.Fatalf("step list S91 starts %s", got)
	}
	if got := dotTone(m, rawRow(t, before, " S92 "), "◉"); got != "claimed" {
		t.Fatalf("step list S92 starts %s", got)
	}
	if got := dotTone(m, rawRow(t, before, "◉ running"), "◉ running"); got != "claimed" {
		t.Fatalf("attempt line starts %s", got)
	}
	m.Update(blinkMsg{})
	after := m.Render()
	if got := dotTone(m, rawRow(t, after, " S91 "), "◉"); got != "faint" {
		t.Fatalf("step list S91 is %s after the tick", got)
	}
	if got := dotTone(m, rawRow(t, after, " S92 "), "◉"); got != "claimed" {
		t.Fatalf("step list S92 is %s after the tick", got)
	}
	if got := dotTone(m, rawRow(t, after, "◉ running"), "◉ running"); got != "faint" {
		t.Fatalf("attempt line is %s after the tick", got)
	}
	if got, want := normalizedDots(m, after), normalizedDots(m, before); got != want {
		t.Fatalf("the page changed more than the working dots:\n%s\n----\n%s", ansi.Strip(before), ansi.Strip(after))
	}
	press(m, "j")
	if got := dotTone(m, rawRow(t, m.Render(), "◉ running"), "◉ running"); got != "claimed" {
		t.Fatalf("steady step's attempt line is %s", got)
	}
	m.Update(blinkMsg{})
	if got := dotTone(m, rawRow(t, m.Render(), "◉ running"), "◉ running"); got != "claimed" {
		t.Fatalf("steady step's attempt line changed to %s", got)
	}
	if got := dotTone(m, rawRow(t, m.Render(), " S91 "), "◉"); got != "claimed" {
		t.Fatalf("S91 is %s on the next tick", got)
	}
}

func TestBlinkDoesNotTickWhenOffOrElsewhere(t *testing.T) {
	t.Run("motion env off", func(t *testing.T) {
		t.Setenv(MotionEnv, "off")
		src := blinkCards()
		m := missionsModel(t, 160, 45, src)
		ticks := recordBlink(m)
		m.motion = newMotion()
		m.Update(tea.WindowSizeMsg{Width: 160, Height: 45})
		m.Update(blinkMsg{})
		if ticks.count != 0 {
			t.Fatalf("scheduled %d ticks with motion off", ticks.count)
		}
		if got := dotTone(m, rawRow(t, m.Render(), " S91 "), "◉"); got != "claimed" {
			t.Fatalf("working dot is %s with motion off", got)
		}
	})
	t.Run("state animations false", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "holotable.json")
		data, _ := json.Marshal(map[string]any{"version": 1, "actors": map[string]any{DemoUser: map[string]any{"animations": false}}})
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(StateEnv, path)
		src := blinkCards()
		m := missionsModel(t, 160, 45, src)
		ticks := recordBlink(m)
		m.motion.off, m.motion.blinkTicking = false, false
		drain(m, m.loadState())
		m.Update(tea.WindowSizeMsg{Width: 160, Height: 45})
		if !m.motion.off || ticks.count != 0 {
			t.Fatalf("animations false left motion off %v with %d ticks", m.motion.off, ticks.count)
		}
	})
	t.Run("another page", func(t *testing.T) {
		src := blinkCards()
		m := missionsModel(t, 160, 45, src)
		press(m, "gi")
		ticks := recordBlink(m)
		m.motion.off, m.motion.blinkTicking = false, false
		m.Update(tea.WindowSizeMsg{Width: 160, Height: 45})
		if ticks.count != 0 {
			t.Fatalf("scheduled %d ticks outside missions", ticks.count)
		}
		press(m, "gm")
		if ticks.count != 1 || !m.motion.blinkTicking {
			t.Fatalf("returning to missions scheduled %d ticks", ticks.count)
		}
		press(m, "gi")
		m.Update(blinkMsg{})
		if ticks.count != 1 || m.motion.blinkTicking {
			t.Fatalf("the chain outlived the page: %d ticks, pending %v", ticks.count, m.motion.blinkTicking)
		}
	})
	t.Run("help covers missions", func(t *testing.T) {
		src := blinkCards()
		m := missionsModel(t, 160, 45, src)
		ticks := enableBlink(m, 160, 45)
		press(m, "?")
		m.Update(blinkMsg{})
		if ticks.count != 1 || m.motion.blinkTicking {
			t.Fatalf("the chain ran under help: %d ticks, pending %v", ticks.count, m.motion.blinkTicking)
		}
	})
	t.Run("no working step", func(t *testing.T) {
		src := blinkCards()
		for i := range src.cards[0].Steps {
			src.cards[0].Steps[i].Working = false
		}
		m := missionsModel(t, 160, 45, src)
		ticks := enableBlink(m, 160, 45)
		m.Update(blinkMsg{})
		if ticks.count != 0 {
			t.Fatalf("scheduled %d ticks with no working step", ticks.count)
		}
		if got := dotTone(m, rawRow(t, m.Render(), " S91 "), "◉"); got != "claimed" {
			t.Fatalf("live dot is %s", got)
		}
		press(m, "enter")
		m.Update(tea.WindowSizeMsg{Width: 160, Height: 45})
		m.Update(blinkMsg{})
		if ticks.count != 0 {
			t.Fatalf("open non-working mission scheduled %d ticks", ticks.count)
		}
	})
	t.Run("repeated updates keep one chain", func(t *testing.T) {
		src := blinkCards()
		m := missionsModel(t, 160, 45, src)
		ticks := enableBlink(m, 160, 45)
		if ticks.count != 1 {
			t.Fatalf("start scheduled %d ticks", ticks.count)
		}
		for i := 0; i < 4; i++ {
			drain(m, m.loadMissions())
		}
		m.Update(tea.WindowSizeMsg{Width: 160, Height: 45})
		if ticks.count != 1 || !m.motion.blinkTicking {
			t.Fatalf("repeated updates scheduled %d ticks, pending %v", ticks.count, m.motion.blinkTicking)
		}
		m.Update(blinkMsg{})
		if ticks.count != 2 {
			t.Fatalf("the next tick scheduled %d ticks", ticks.count)
		}
		cards, err := src.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		m.Update(missionsMsg{seq: m.msn.seq + 1, cards: cards})
		if ticks.count != 2 || !m.motion.blinkTicking {
			t.Fatalf("a list answer scheduled %d ticks, pending %v", ticks.count, m.motion.blinkTicking)
		}
	})
}

func TestDemoHasWorkingAndSteadyLiveSteps(t *testing.T) {
	src := NewDemoMissions(time.Now())
	working := map[string]bool{}
	steady := map[string]bool{}
	for _, c := range src.cards {
		for _, s := range c.Steps {
			if !s.Live {
				continue
			}
			if s.Working {
				working[c.Handle+"/"+s.ID] = true
			} else {
				steady[c.Handle+"/"+s.ID] = true
			}
		}
	}
	for _, want := range []string{"dotfiles/tracker-sync/S03", "dotfiles/rex-tabs/S02"} {
		if !working[want] {
			t.Fatalf("%s is not working", want)
		}
	}
	if !steady["dotfiles/rex-tabs/S03"] || working["dotfiles/rex-tabs/S03"] {
		t.Fatal("dotfiles/rex-tabs S03 must be live and not working")
	}
}
