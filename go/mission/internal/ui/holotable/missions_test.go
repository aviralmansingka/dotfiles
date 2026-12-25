package holotable

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

type recordingMissions struct {
	*DemoMissions
	set []string
}

func (r *recordingMissions) SetModel(ctx context.Context, handle, step, harness, model string) error {
	r.set = append(r.set, strings.Join([]string{handle, step, harness, model}, " "))
	return r.DemoMissions.SetModel(ctx, handle, step, harness, model)
}

func (r *recordingMissions) SetJudgeModel(ctx context.Context, handle, step, model string) error {
	r.set = append(r.set, strings.Join([]string{handle, step, "judge", model}, " "))
	return r.DemoMissions.SetJudgeModel(ctx, handle, step, model)
}

func missionsModel(t *testing.T, w, h int, src MissionSource) *Model {
	t.Helper()
	m := seeded(t, w, h, WithMissions(src), WithMissionRepo("dotfiles"), WithMissionModels(map[string][]string{"claude": {"claude-haiku-5-5"}}))
	press(m, "gm")
	return m
}

func screenText(m *Model) string { return strings.Join(plain(m), "\n") }

func TestMissionsBoardFollowsTheTabRepo(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {130, 40}, {50, 30}} {
		m := missionsModel(t, size[0], size[1], NewDemoMissions(time.Now()))
		assertFrame(t, m, size[0], size[1])
		screen := screenText(m)
		for _, want := range []string{"missions", "dotfiles", "YOUR CALL", "Judges vote"} {
			if !strings.Contains(screen, want) {
				t.Fatalf("%v: board lacks %q:\n%s", size, want, screen)
			}
		}
		if strings.Contains(screen, "Quarterly access review") {
			t.Fatalf("%v: board shows another repo's mission:\n%s", size, screen)
		}
		press(m, "a")
		assertFrame(t, m, size[0], size[1])
		if size[0] > 100 && !strings.Contains(screenText(m), "Quarterly access") {
			t.Fatalf("%v: a does not show every repo:\n%s", size, screenText(m))
		}
	}
}

func TestPhoneTallyKeepsLargeDoneCount(t *testing.T) {
	src := NewDemoMissions(time.Now())
	src.cards = slices.Repeat(src.cards, 128)
	m := missionsModel(t, 48, 40, src)
	seesAll(t, m, "◆ 128", "◉ 256", "○ 128", "✓ done 128")
}

func TestOnlyDoneMissionsStillOpenByHandle(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		src := NewDemoMissions(time.Now())
		src.cards = []MissionCard{{Handle: "dotfiles/last", Repo: "dotfiles", Title: "Last mission", Lane: LaneDone, Status: "succeeded"}}
		m := missionsModel(t, size[0], size[1], src)
		seesAll(t, m, "Nothing running or ready", "d shows 1 done")
		press(m, "jl", "enter")
		if m.msn.sel != "" || m.msn.open != "" {
			t.Fatalf("%v selected or opened a hidden card", size)
		}
		m.msn.open = "dotfiles/last"
		seesAll(t, m, "Last mission", "dotfiles/last")
		press(m, "d", "esc")
		seesAll(t, m, "d shows 1 done")
		press(m, "d", "enter")
		seesAll(t, m, "Last mission", "dotfiles/last")
	}
}

func TestMissionFinishingOnItsPageStaysOpen(t *testing.T) {
	src := NewDemoMissions(time.Now())
	src.cards = src.cards[:1]
	m := missionsModel(t, 160, 45, src)
	press(m, "enter")
	src.cards[0].Status, src.cards[0].Lane = "succeeded", LaneDone
	drain(m, m.loadMissions())
	seesAll(t, m, "dotfiles/tracker-sync", "DONE")
	press(m, "esc")
	seesAll(t, m, "d shows 1 done")
}

func TestMissionsBoardKeysSitOnTheLastRow(t *testing.T) {
	m := missionsModel(t, 160, 45, NewDemoMissions(time.Now()))
	rows := plain(m)
	if !strings.Contains(rows[len(rows)-1], "h/j/k/l move") {
		t.Fatalf("the key hints are not on the last row:\n%s", strings.Join(rows, "\n"))
	}
}

func TestMissionsSidebarCountsYourCalls(t *testing.T) {
	src := NewDemoMissions(time.Now())
	src.cards = append(src.cards, MissionCard{Handle: "other/broken", Repo: "other", Title: "Broken", Lane: LaneCall, Status: "failed"})
	m := missionsModel(t, 160, 45, src)
	check := func(want int) {
		t.Helper()
		i := slices.IndexFunc(m.side, func(r sideRow) bool { return r.kind == entryMissions })
		if i < 0 {
			t.Fatal("the sidebar has no Missions row")
		}
		if got := m.side[i].count; got != want {
			t.Fatalf("Missions counts %d, want %d", got, want)
		}
	}
	check(2)
	press(m, "a")
	check(3)
	press(m, "a")
	check(2)
}

func TestMissionPageFocusesTheRunningStep(t *testing.T) {
	m := missionsModel(t, 160, 45, NewDemoMissions(time.Now()))
	press(m, "l", "enter")
	assertFrame(t, m, 160, 45)
	screen := screenText(m)
	for _, want := range []string{"S03 · Apply the edit through Redefine", "RUNS ON", "claude-sonnet-5-5 now ↻ claude-opus-5-5 next", "VERIFIERS", "ATTEMPTS", "C01 accepted"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("the page lacks %q:\n%s", want, screen)
		}
	}
	press(m, "esc")
	if !strings.Contains(screenText(m), "YOUR CALL") {
		t.Fatalf("esc does not go back to the board:\n%s", screenText(m))
	}
}

func TestModelPickWritesTheStepLabels(t *testing.T) {
	src := &recordingMissions{DemoMissions: NewDemoMissions(time.Now())}
	m := missionsModel(t, 160, 45, src)
	press(m, "l", "enter", "j", "m")
	if !strings.Contains(screenText(m), "claude-haiku-5-5") {
		t.Fatalf("the picker lacks the configured model:\n%s", screenText(m))
	}
	press(m, "j", "enter")
	if len(src.set) != 1 || src.set[0] != "dotfiles/tracker-sync S04 codex gpt-5-codex" {
		t.Fatalf("set %q", src.set)
	}
	if !strings.Contains(screenText(m), "S04 runs on codex · gpt-5-codex from its next attempt") {
		t.Fatalf("no confirmation:\n%s", screenText(m))
	}
}

func TestASpecConflictAndABacklogShow(t *testing.T) {
	src := NewDemoMissions(time.Now())
	src.cards[0].Lane = LaneCall
	src.cards[0].Conflict = []MissionChange{{Part: "Goal", Mission: "Cody's goal", Tracker: "Aviral's goal"}}
	for i := range 2 {
		src.cards[i].Target, src.cards[i].Waiting, src.cards[i].SyncError = "GitHub ana/repo", i+1, "github: 502"
	}
	m := missionsModel(t, 160, 45, src)
	board := screenText(m)
	for _, want := range []string{"GitHub ana/repo is behind by 3 writes · github: 502", "≠ spec conflict", "YOUR CALL 2"} {
		if !strings.Contains(board, want) {
			t.Errorf("the board lacks %q:\n%s", want, board)
		}
	}
	for _, size := range [][2]int{{160, 45}, {50, 45}} {
		m := missionsModel(t, size[0], size[1], src)
		m.msn.open = "dotfiles/tracker-sync"
		page := screenText(m)
		for _, want := range []string{"SPEC CONFLICT", "Cody's goal", "Aviral's goal", "/keep mission", "is behind by 1 write"} {
			if !strings.Contains(page, want) {
				t.Errorf("the %v page lacks %q:\n%s", size, want, page)
			}
		}
	}
}

func TestAFrozenStepKeepsItsModel(t *testing.T) {
	src := &recordingMissions{DemoMissions: NewDemoMissions(time.Now())}
	m := missionsModel(t, 160, 45, src)
	press(m, "l", "enter", "k", "k", "m")
	if m.msn.pick != nil {
		t.Fatal("a merged step opened the picker")
	}
	if !strings.Contains(screenText(m), "S01 keeps its model: it is merged and frozen") {
		t.Fatalf("no reason shown:\n%s", screenText(m))
	}
	press(m, "enter")
	if len(src.set) != 0 {
		t.Fatalf("a merged step was written: %q", src.set)
	}
}

func TestARunningStepTakesAModelForItsNextAttempt(t *testing.T) {
	src := &recordingMissions{DemoMissions: NewDemoMissions(time.Now())}
	m := missionsModel(t, 160, 45, src)
	press(m, "l", "enter", "m")
	screen := screenText(m)
	if m.msn.pick == nil || !strings.Contains(screen, "attempt #2 keeps claude-sonnet-5-5") || !strings.Contains(screen, "attempt #3 starts on the new model") {
		t.Fatalf("the picker on a running step:\n%s", screen)
	}
	press(m, "j", "enter")
	if len(src.set) != 1 || src.set[0] != "dotfiles/tracker-sync S03 claude claude-sonnet-5-5" {
		t.Fatalf("set %q", src.set)
	}
	if !strings.Contains(screenText(m), "claude-sonnet-5-5 now") {
		t.Fatalf("the running model changed on screen:\n%s", screenText(m))
	}
}

func TestTabPicksTheJudgesModel(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {50, 50}} {
		src := &recordingMissions{DemoMissions: NewDemoMissions(time.Now())}
		m := missionsModel(t, size[0], size[1], src)
		m.msn.open, m.msn.step = "dotfiles/tracker-sync", 2
		press(m, "m", "tab")
		assertFrame(t, m, size[0], size[1])
		if screen := screenText(m); !strings.Contains(screen, "▸ judge") || strings.Contains(screen, " claude   codex ") {
			t.Fatalf("the judge picker:\n%s", screen)
		}
		press(m, "j", "enter")
		if len(src.set) != 1 || src.set[0] != "dotfiles/tracker-sync S03 judge claude-haiku-5-5" {
			t.Fatalf("set %q", src.set)
		}
		if screen := screenText(m); !strings.Contains(screen, "judge    pi · claude-haiku-5-5") {
			t.Fatalf("the page does not show the judge's model:\n%s", screen)
		}
	}
}

func TestAStepUnderReviewStillTakesAJudge(t *testing.T) {
	src := &recordingMissions{DemoMissions: NewDemoMissions(time.Now())}
	m := missionsModel(t, 160, 45, src)
	m.msn.open, m.msn.step = "dotfiles/judge-panel", 1
	press(m, "m")
	if m.msn.pick == nil || !m.msn.pick.judge {
		t.Fatalf("m on a passed step does not pick its judge:\n%s", screenText(m))
	}
	press(m, "tab")
	if !m.msn.pick.judge {
		t.Fatal("tab offered the trooper's model on a passed step")
	}
	press(m, "j", "enter")
	if len(src.set) != 1 || !strings.HasPrefix(src.set[0], "dotfiles/judge-panel S02 judge ") {
		t.Fatalf("set %q", src.set)
	}
}

func TestModelPickEscapeWritesNothing(t *testing.T) {
	src := &recordingMissions{DemoMissions: NewDemoMissions(time.Now())}
	m := missionsModel(t, 160, 45, src)
	press(m, "l", "enter", "j", "m", "l", "esc")
	if len(src.set) != 0 {
		t.Fatalf("esc wrote %q", src.set)
	}
}
