package holotable

import (
	"context"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func parkedCard(handle string) MissionCard {
	return MissionCard{
		Handle: handle, Repo: "dotfiles", Title: "Wait for the merge", Goal: "Go on after the merge.",
		Status: string(mission.StatusParked), Lane: LaneRunning, Parked: "#1122",
		Allows: []mission.Action{"stop", "cancel"},
		Steps:  []MissionStep{{ID: "S01", Title: "Inspect the result", Status: "pending", Harness: "pi"}},
	}
}

func parkedSource() *DemoMissions {
	src := NewDemoMissions(time.Now())
	src.cards = []MissionCard{
		parkedCard("dotfiles/parked"),
		{Handle: "dotfiles/needs-you", Repo: "dotfiles", Title: "Needs your call", Status: "waiting", Lane: LaneCall,
			Steps: []MissionStep{{ID: "S01", Title: "Answer", Status: "pending", Harness: "pi"}}},
	}
	return src
}

func TestParkedMissionSitsInRunningAndNotYourCall(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		m := missionsModel(t, size[0], size[1], parkedSource())
		assertFrame(t, m, size[0], size[1])
		board := screenText(m)
		seesAll(t, m, "RUNNING", "YOUR CALL", "Wait for the merge", "parked · waits for #1122")
		for _, c := range m.laneCards(LaneCall) {
			if c.Handle == "dotfiles/parked" {
				t.Fatalf("%v: the parked mission is under YOUR CALL", size)
			}
		}
		if m.callCount() != 1 {
			t.Fatalf("%v: YOUR CALL count is %d", size, m.callCount())
		}
		if m.phone() {
			running, parked, call := -1, -1, -1
			for i, row := range plain(m) {
				switch {
				case strings.Contains(row, "RUNNING"):
					running = i
				case strings.Contains(row, "YOUR CALL"):
					call = i
				case strings.Contains(row, "Wait for the merge"):
					parked = i
				}
			}
			if parked < 0 || running < 0 || parked < running || parked == call {
				t.Fatalf("%v: phone board placed the parked mission at %d (running %d, call %d):\n%s", size, parked, running, call, board)
			}
			if call < 0 || running < call {
				t.Fatalf("%v: phone board lane order is wrong:\n%s", size, board)
			}
		} else {
			runX, _ := cellOf(t, m, "RUNNING")
			titleX, _ := cellOf(t, m, "Wait for the merge")
			if titleX < runX-2 {
				t.Fatalf("%v: parked card title at column %d, RUNNING at %d:\n%s", size, titleX, runX, board)
			}
		}
		m.msn.open = "dotfiles/parked"
		assertFrame(t, m, size[0], size[1])
		page := screenText(m)
		for _, want := range []string{"PARKED", "parked · waits for #1122", "Wait for the merge"} {
			if !strings.Contains(page, want) {
				t.Fatalf("%v: open mission lacks %q:\n%s", size, want, page)
			}
		}
	}
}

func TestParkedMissionChannelListUsesItsOwnGlyph(t *testing.T) {
	if parkedIcon == "" || missionStatusGlyph(string(mission.StatusParked)) != parkedIcon {
		t.Fatalf("parked glyph = %q, icon %q", missionStatusGlyph(string(mission.StatusParked)), parkedIcon)
	}
	for _, status := range mission.Statuses {
		if status != mission.StatusParked && missionStatusGlyph(string(status)) == parkedIcon {
			t.Fatalf("%s shares the parked glyph %q", status, parkedIcon)
		}
	}
	s := tempStore(t)
	if err := s.CreateChannel(context.Background(), "m/sandbox/parked", false, DemoUser); err != nil {
		t.Fatal(err)
	}
	m := open(t, s, DemoUser, 160, 45, WithProjects(statusBook{NewDemoProjects(), map[string]string{"parked": string(mission.StatusParked)}}))
	if got, want := m.statusColor(string(mission.StatusParked)).Render("x"), m.pal.fg(m.pal.muted).Render("x"); got != want {
		t.Fatalf("parked status color is not muted")
	}
	frame := screenText(m)
	if !strings.Contains(frame, parkedIcon) {
		t.Fatalf("the sidebar lacks the parked glyph:\n%s", frame)
	}
	drain(m, m.goView(view{kind: entryProjects}))
	projects := screenText(m)
	if !strings.Contains(projects, parkedIcon+" parked") {
		t.Fatalf("the Projects view lacks the parked glyph and status:\n%s", projects)
	}
}

func TestParkedMissionLightStaysSteadyWithAHeldRun(t *testing.T) {
	src := NewDemoMissions(time.Now())
	card := parkedCard("dotfiles/parked")
	card.Steps = []MissionStep{{
		ID: "S01", Title: "Inspect the result", Status: "running", Live: true, Working: false,
		Harness: "pi", Agent: "trooper-parked-1", Budget: 3,
		Attempts: []MissionAttempt{{ID: "run-1", Agent: "trooper-parked-1", Status: "running", Active: true, Started: time.Now().Add(-time.Minute)}},
	}}
	src.cards = []MissionCard{card}
	m := missionsModel(t, 160, 45, src)
	ticks := enableBlink(m, 160, 45)
	if ticks.count != 0 {
		t.Fatalf("a parked mission scheduled %d blink ticks", ticks.count)
	}
	press(m, "enter")
	before := screenText(m)
	m.Update(blinkMsg{})
	if after := screenText(m); before != after {
		t.Fatalf("the parked mission page changed on a blink tick:\n%s\n----\n%s", before, after)
	}
	seesAll(t, m, "PARKED", "◉ S01", "trooper-parked-1")
}

func TestParkedMissionKeysStopResumeAndCancel(t *testing.T) {
	src := parkedSource()
	handle := "dotfiles/parked"
	m, r := lifeModel(t, src, handle)
	press(m, "enter")
	press(m, " S", "enter")
	must(t, src.thread(handle, func(c *MissionCard) error {
		c.Status, c.Lane, c.Parked = string(mission.StatusStopped), LaneReady, ""
		c.Allows = []mission.Action{"resume", "cancel"}
		return nil
	}))
	drain(m, m.loadMissions())
	press(m, " u")
	must(t, src.thread(handle, func(c *MissionCard) error {
		c.Status, c.Lane, c.Parked = string(mission.StatusParked), LaneRunning, "#1122"
		c.Allows = []mission.Action{"stop", "cancel"}
		return nil
	}))
	drain(m, m.loadMissions())
	press(m, " X", "stop", "enter")
	want := []string{
		"aviral: stop " + handle,
		"aviral: resume " + handle,
		"aviral: cancel " + handle + " --note stop",
	}
	if got := strings.Join(r.calls, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func TestParkedMissionTasksPageShowsWaitingReasonWithoutClaim(t *testing.T) {
	at := time.Now().Truncate(time.Second)
	pinNow(t, at)
	row := Task{
		ID: "sandbox/parked/S01", Step: "S01", Title: "Inspect the result", Channel: "m/sandbox/parked",
		State: TaskWaiting, Reason: "parked · waits for #1122", CreatedAt: at.Add(-time.Hour),
		Labels: map[string]string{"harness": "pi"}, Allows: []mission.Action{"cancel"},
	}
	src := &DemoTasks{tasks: []*Task{&row}, events: map[string][]TaskEvent{}, version: 1, changed: make(chan struct{})}
	m := open(t, tempStore(t), DemoUser, 160, 45, WithTasks(src))
	press(m, "gt")
	assertFrame(t, m, 160, 45)
	seesAll(t, m, "◌ waiting", "parked · waits for #1122")
	press(m, "enter")
	card := threadColumn(m)
	seesAll(t, m, "reason", "parked · waits for #1122", "space X cancel the mission…")
	for _, not := range []string{"space c claim", "claim the step", "unblock"} {
		if strings.Contains(card, not) {
			t.Fatalf("a parked waiting task offers %q:\n%s", not, card)
		}
	}
}
