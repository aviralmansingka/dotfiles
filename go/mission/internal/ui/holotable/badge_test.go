package holotable

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

func TestRoleBadge(t *testing.T) {
	for _, c := range []struct {
		id, badge string
		role      Role
		mission   string
		n         int
	}{
		// The human's table.
		{"aviral", "AV", RoleHuman, "", 0},
		{"aviral/commander", "CO", RoleCommander, "", 0},
		{"aviral/captain-bus-store", "C", RoleCaptain, "bus-store", 0},
		{"aviral/trooper-bus-store-1", "T1", RoleTrooper, "bus-store", 1},
		{"aviral/trooper-bus-store-2", "T2", RoleTrooper, "bus-store", 2},
		{"aviral/trooper-bus-store-3", "T3", RoleTrooper, "bus-store", 3},
		{"aviral/trooper-bus-store-12", "T12", RoleTrooper, "bus-store", 12},
		{"aviral/judge-bus-store-1", "J1", RoleJudge, "bus-store", 1},
		{"aviral/judge-bus-store-2", "J2", RoleJudge, "bus-store", 2},
		{"aviral/scout-bus-store-1", "R1", RoleScout, "bus-store", 1},
		{"aviral/trooper-bus-store", "T", RoleTrooper, "bus-store", 0},
		{"aviral/pi-editor", "PE", RoleUnknown, "", 0},
		{"ana/judge-bus-store-1", "J1", RoleJudge, "bus-store", 1},
		// The parse does not depend on the mission's name.
		{"aviral/trooper-holotable-1", "T1", RoleTrooper, "holotable", 1},
		{"aviral/captain-holotable-comms", "C", RoleCaptain, "holotable-comms", 0},
		{"aviral/judge-ledger-to-bus-2", "J2", RoleJudge, "ledger-to-bus", 2},
		// Edge cases.
		{"aviral/judge-1", "J1", RoleJudge, "", 1}, // no mission
		{"aviral/judge", "J", RoleJudge, "", 0},    // bare role
		{"aviral/", "AV", RoleHuman, "", 0},        // empty profile: the user
		{"", "?", RoleUnknown, "", 0},              // nothing at all
		{"aviral/trooper-bus-store-007", "T7", RoleTrooper, "bus-store", 7},
		{"aviral/TROOPER-Bus-Store-1", "T1", RoleTrooper, "Bus-Store", 1},
		{"aviral/Commander", "CO", RoleCommander, "", 0},
		{"Aviral", "AV", RoleHuman, "", 0},
		{"aviral/captain-bus-store-2", "C", RoleCaptain, "bus-store", 2}, // a captain is never numbered
		{"aviral/scout-x-12", "R12", RoleScout, "x", 12},
		{"aviral/editor", "ED", RoleUnknown, "", 0},
		{"aviral/bus-store-1", "BS", RoleUnknown, "", 0},
		{"a", "A", RoleHuman, "", 0},
	} {
		badge, role, mission, n := RoleBadge(c.id)
		if badge != c.badge || role != c.role || mission != c.mission || n != c.n {
			t.Errorf("RoleBadge(%q) = %q %s %q %d, want %q %s %q %d", c.id, badge, role, mission, n, c.badge, c.role, c.mission, c.n)
		}
	}
}

// The badge is the avatar, three cells wide and left-aligned, in the role's
// colour; the thread summary stacks badges; the sidebar header shows the
// acting actor's badge and name.
func TestBadgesInAvatarsStackAndSidebar(t *testing.T) {
	m := seeded(t, 160, 45)
	selectSide(t, m, "# bus-store")
	main := mainColumn(m)
	for _, want := range []string{" C    captain-bus-store  ", " J1   judge-bus-store-1  ", " T1   trooper-bus-store-1  ", "C J1 T1 4 replies"} {
		if !strings.Contains(main, want) {
			t.Fatalf("channel lacks %q:\n%s", want, main)
		}
	}
	frame := m.Render()
	for _, c := range []struct{ actor, badge, bg string }{
		{"aviral/judge-bus-store-1", "J1 ", bgSeq(m.pal.roleJudge)},
		{"aviral/captain-bus-store", "C  ", bgSeq(m.pal.roleCaptain)},
		{"aviral/trooper-bus-store-1", "T1 ", bgSeq(m.pal.roleTrooper)},
	} {
		av := m.avatar(c.actor)
		if ansi.Strip(av) != c.badge || !strings.Contains(av, bgCode(c.bg)) || !strings.Contains(frame, av) {
			t.Fatalf("avatar %q is not drawn three cells wide on its role colour", c.badge)
		}
	}
	if m.roleColor("ana/judge-x-2", RoleJudge) != m.roleColor("aviral/judge-y-1", RoleJudge) {
		t.Fatal("judges of two users differ in colour")
	}
	if m.roleColor("aviral/pi-editor", RoleUnknown) != m.pal.author("aviral/pi-editor") {
		t.Fatal("an unknown role does not keep its hash colour")
	}
	// The summary stack: at most four, then +N.
	it := item{replies: 6, participants: []string{"aviral/captain-x", "aviral/judge-x-1", "aviral/trooper-x-1", "aviral/trooper-x-2", "aviral/scout-x-1", "aviral"}}
	if got := ansi.Strip(m.summary(it, 0, 80)); !strings.HasPrefix(got, "C J1 T1 T2 +2 6 replies") {
		t.Fatalf("stack %q", got)
	}
	// Sidebar header: the badge and the name, for the human and a profile.
	if rows := sidebarRows(m); rows[1] != "AV aviral" {
		t.Fatalf("sidebar header %q", rows[1])
	}
	if !strings.Contains(m.Render(), m.badge("aviral")) || !strings.Contains(m.badge("aviral"), bgCode(bgSeq(m.pal.roleHuman))) {
		t.Fatal("the human's badge is not green")
	}
	cmdr := open(t, tempStore(t), "aviral/commander", 80, 24)
	if rows := sidebarRows(cmdr); rows[1] != "CO commander" {
		t.Fatalf("commander's sidebar header %q", rows[1])
	}
	// The inbox uses the same avatars.
	press(m, "gi")
	if main := mainColumn(m); !strings.Contains(main, " J1   judge-bus-store-1  ") {
		t.Fatalf("the inbox lacks the badge avatar:\n%s", main)
	}
}

// The task row's state fact and the card's owner, holder and history carry
// the badge before the long name.
func TestBadgesInTasks(t *testing.T) {
	m, _, _ := tasksAt(t, 160, 45)
	row := rowOf(t, m, "S03 CLI verbs")
	if !strings.Contains(row, "T1 trooper-bus-store-1 · 9:32 left") {
		t.Fatalf("task row %q", row)
	}
	if !strings.Contains(m.Render(), m.badge("aviral/trooper-bus-store-1")+" "+m.bMuted().Render("trooper-bus-store-1 · 9:32 left")) {
		t.Fatal("the row's badge is not styled")
	}
	selectTask(t, m, "dotfiles/bus-store/S03")
	press(m, "enter")
	pane := threadColumn(m)
	for _, want := range []string{"◉ claimed · by T1 trooper-bus-store-1", "· 9:32 left", "owner  AV aviral", "C   task created by", "T1  task claimed by"} {
		if !strings.Contains(pane, want) {
			t.Fatalf("card lacks %q:\n%s", want, pane)
		}
	}
	if strings.Contains(pane, "via aviral") {
		t.Fatalf("the card says via for the acting user:\n%s", pane)
	}
}

// "via user" shows only for another user's actors.
func TestViaOnlyForOtherUsers(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/judge-bus-store-1", Text: "mine"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "ana/judge-bus-store-2", Text: "hers"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "ana", Text: "ana herself"})
	m := open(t, s, "aviral/commander", 160, 45)
	selectSide(t, m, "# bus-store")
	main := mainColumn(m)
	for _, want := range []string{"J1   judge-bus-store-1  ", "J2   judge-bus-store-2 via ana  ", "AN   ana  "} {
		if !strings.Contains(main, want) {
			t.Fatalf("channel lacks %q:\n%s", want, main)
		}
	}
	if strings.Contains(main, "via aviral") {
		t.Fatalf("the acting user's actor says via:\n%s", main)
	}
	if m.who("ana/judge-x-1") != "judge-x-1 via ana" || m.who("aviral/judge-x-1") != "judge-x-1" || m.who("aviral") != "aviral" {
		t.Fatal("who")
	}
}

// The mission follows a captain's, trooper's, judge's or scout's name only
// in a cross-mission channel, where badges of two missions would collide;
// the commander and humans never get it.
func TestMissionSuffixOnlyOutsideMissionChannels(t *testing.T) {
	s := tempStore(t)
	for _, ch := range []string{"general", "m/dotfiles/bus-store"} {
		post(t, s, bus.PostInput{Channel: ch, Author: "aviral/trooper-bus-store-1", Text: "trooper in " + ch})
		post(t, s, bus.PostInput{Channel: ch, Author: "aviral/captain-bus-store", Text: "captain in " + ch})
		post(t, s, bus.PostInput{Channel: ch, Author: "ana/judge-bus-store-2", Text: "judge in " + ch})
	}
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/commander", Text: "commander"})
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/pi-editor", Text: "unknown"})
	m := open(t, s, "aviral", 160, 45)
	main := mainColumn(m)
	for _, want := range []string{"trooper-bus-store-1 · bus-store  ", "judge-bus-store-2 · bus-store via ana  ",
		"captain-bus-store · bus-store  ", "commander  ", "pi-editor  "} {
		if !strings.Contains(main, want) {
			t.Fatalf("#general lacks %q:\n%s", want, main)
		}
	}
	for _, not := range []string{"commander ·", "pi-editor ·", "aviral ·"} {
		if strings.Contains(main, not) {
			t.Fatalf("#general has %q:\n%s", not, main)
		}
	}
	selectSide(t, m, "# bus-store")
	if main := mainColumn(m); strings.Contains(main, "· bus-store") || !strings.Contains(main, "trooper-bus-store-1  ") {
		t.Fatalf("a mission channel names the mission:\n%s", main)
	}
	if missionSuffix("aviral/scout-x-1", "commander") != " · x" || missionSuffix("aviral/scout-x-1", "m/r/x") != "" {
		t.Fatal("missionSuffix")
	}
	// Captains get it too; the commander and humans never.
	if missionSuffix("aviral/captain-x", "general") != " · x" || missionSuffix("aviral/captain-x", "m/r/x") != "" ||
		missionSuffix("aviral/commander", "general") != "" || missionSuffix("aviral", "general") != "" {
		t.Fatal("missionSuffix for captain, commander or human")
	}
}

// bgCode is a background's SGR parameters, as they show inside a combined
// sequence such as bold, foreground and background together.
func bgCode(seq string) string { return strings.TrimSuffix(strings.TrimPrefix(seq, "\x1b["), "m") }
