package holotable

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode"

	"mission.local/prototype/internal/domain/mission"
)

func mergingCard(handle, status, waits string) MissionCard {
	return MissionCard{
		Handle: handle, Repo: "dotfiles", Title: "Bring it to its merge", Goal: "The change is on main.",
		Status: status, Lane: LaneRunning, Merging: waits, PullURL: "https://github.com/acme/widgets/pull/7",
		Allows: []mission.Action{"stop", "cancel"},
		Steps: []MissionStep{
			{ID: "S01", Title: "Build it", Status: "passed", Harness: "pi"},
			{ID: "S02", Title: "Fix: Take main in", Status: "running", Harness: "pi"},
		},
	}
}

func TestAMergingMissionSaysWhatItWaitsFor(t *testing.T) {
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local)
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		for _, c := range []struct {
			status mission.MissionStatus
			waits  string
			check  time.Time
			want   string
		}{
			{mission.StatusMerging, "checks running", at.Add(30 * time.Minute), "merging · checks running · #7 · next check 09:30"},
			{mission.StatusMerging, "in the merge queue", time.Time{}, "merging · in the merge queue · #7"},
			{mission.StatusWaiting, "conflicts with main", time.Time{}, "merging · conflicts with main · #7"},
			{mission.StatusRunning, "fixing a conflict", time.Time{}, "fixing a conflict · #7"},
		} {
			card := mergingCard("dotfiles/merging", string(c.status), c.waits)
			card.NextCheck = c.check
			lane := "RUNNING"
			if c.status == mission.StatusWaiting {
				card.Lane, lane = LaneCall, "YOUR CALL"
			}
			src := NewDemoMissions(at)
			src.cards = []MissionCard{card}
			m := missionsModel(t, size[0], size[1], src)
			assertFrame(t, m, size[0], size[1])
			seesAll(t, m, lane)
			seesWrapped(t, m, mergingIcon+" "+c.want)
			m.msn.open = card.Handle
			assertFrame(t, m, size[0], size[1])
			seesWrapped(t, m, mergingIcon+" "+c.want)
			seesAll(t, m, "Fix: Take main in")
		}
	}
}

func TestAParkedMissionShowsItsNextCheck(t *testing.T) {
	card := parkedCard("dotfiles/parked")
	card.NextCheck = time.Date(2026, 12, 28, 9, 30, 0, 0, time.Local)
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		src := NewDemoMissions(time.Now())
		src.cards = []MissionCard{card}
		m := missionsModel(t, size[0], size[1], src)
		seesWrapped(t, m, "parked · waits for #1122 · next check 09:30")
		m.msn.open = card.Handle
		assertFrame(t, m, size[0], size[1])
		seesWrapped(t, m, "parked · waits for #1122 · next check 09:30")
	}
}

func TestAMergingMissionStaysInTheChannelListWithItsOwnGlyph(t *testing.T) {
	for _, status := range mission.Statuses {
		if status != mission.StatusMerging && missionStatusGlyph(string(status)) == mergingIcon {
			t.Fatalf("%s shares the merging glyph", status)
		}
	}
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		s := tempStore(t)
		must(t, s.CreateChannel(context.Background(), "m/sandbox/parked", false, DemoUser))
		m := open(t, s, DemoUser, size[0], size[1], WithProjects(statusBook{NewDemoProjects(), map[string]string{"parked": string(mission.StatusMerging)}}))
		if size[0] == 160 {
			seesAll(t, m, mergingIcon)
		}
		drain(m, m.goView(view{kind: entryProjects}))
		seesAll(t, m, mergingIcon+" merging")
	}
}

func TestTasksShowWhatAMergingMissionWaitsFor(t *testing.T) {
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local)
	pinNow(t, at)
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		row := Task{
			ID: "sandbox/merging/S01", Step: "S01", Title: "Build it", Channel: "m/sandbox/merging",
			State: TaskWaiting, Reason: "merging · checks running", NextCheck: at.Add(15 * time.Minute), CreatedAt: at.Add(-time.Hour),
			Labels: map[string]string{"harness": "pi"},
		}
		src := &DemoTasks{tasks: []*Task{&row}, events: map[string][]TaskEvent{}, version: 1, changed: make(chan struct{})}
		m := open(t, tempStore(t), DemoUser, size[0], size[1], WithTasks(src))
		press(m, "gt")
		assertFrame(t, m, size[0], size[1])
		seesAll(t, m, mergingIcon+" merging · checks")
		press(m, "enter")
		if size[0] == 160 {
			seesAll(t, m, "merging · checks running")
		} else {
			seesWrapped(t, m, "merging · checks running · next check 09:15")
		}
	}
}

func seesWrapped(t *testing.T, m *Model, want string) {
	t.Helper()
	side := 0
	if !m.phone() {
		side, _, _ = m.columns()
	}
	var text strings.Builder
	for _, row := range plain(m) {
		text.WriteString(string([]rune(row)[side:]) + " ")
	}
	got := strings.Join(strings.FieldsFunc(text.String(), func(r rune) bool { return unicode.IsSpace(r) || r == '│' }), " ")
	if !strings.Contains(got, want) {
		t.Fatalf("the screen lacks %q:\n%s", want, screenText(m))
	}
}

func TestCommsSaysWhatAMergingMissionWaitsFor(t *testing.T) {
	card := mergingCard("dotfiles/merging", string(mission.StatusMerging), "checks running")
	if got, _ := cardNews(card); got != "checks running · #7" {
		t.Fatalf("news: %q", got)
	}
	card.Merging, card.NextCheck = "", time.Date(2026, 12, 28, 9, 30, 0, 0, time.Local)
	if got, _ := cardNews(card); got != "waits for the merge · #7 · next check 09:30" {
		t.Fatalf("news: %q", got)
	}
	if got := cardState(card); got != "merging" {
		t.Fatalf("state: %q", got)
	}
}
