package holotable

import (
	"strconv"
	"strings"
	"testing"
	"time"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

func TestRoleBadge(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		id, badge string
		role      Role
		mission   string
		n         int
	}{
		// The human's table: every badge is exactly three characters.
		{"aviral", "AVI", RoleHuman, "", 0},
		{"kanishk", "KAN", RoleHuman, "", 0},
		{"ram", "RAM", RoleHuman, "", 0},
		{"bo", "BO ", RoleHuman, "", 0},                                    // a shorter name is padded
		{"aviral/commander-dotfiles", "COM", RoleCommander, "dotfiles", 0}, // a repo's commander
		{"aviral/commander", "COM", RoleCommander, "", 0},                  // a bare commander
		{"aviral/captain-bus-store", "CAP", RoleCaptain, "bus-store", 0},
		{"aviral/trooper-bus-store-1", "T01", RoleTrooper, "bus-store", 1},
		{"aviral/trooper-bus-store-2", "T02", RoleTrooper, "bus-store", 2},
		{"aviral/trooper-bus-store-12", "T12", RoleTrooper, "bus-store", 12},
		{"aviral/judge-bus-store-1", "J01", RoleJudge, "bus-store", 1},
		{"aviral/judge-bus-store-2", "J02", RoleJudge, "bus-store", 2},
		{"aviral/scout-bus-store-1", "R01", RoleScout, "bus-store", 1},
		{"aviral/trooper-bus-store", "T01", RoleTrooper, "bus-store", 1}, // no number reads as 1
		{"aviral/judge-bus-store-99", "J99", RoleJudge, "bus-store", 99},
		{"aviral/judge-bus-store-100", "J++", RoleJudge, "bus-store", 100},
		{"aviral/scout-x-1234", "R++", RoleScout, "x", 1234},
		{"aviral/pi-editor", "PIE", RoleUnknown, "", 0}, // letters only, - skipped
		{"ana/judge-bus-store-1", "J01", RoleJudge, "bus-store", 1},
		// The parse does not depend on the mission's name.
		{"aviral/trooper-holotable-1", "T01", RoleTrooper, "holotable", 1},
		{"aviral/captain-holotable-comms", "CAP", RoleCaptain, "holotable-comms", 0},
		{"aviral/judge-ledger-to-bus-2", "J02", RoleJudge, "ledger-to-bus", 2},
		// Edge cases.
		{"aviral/judge-1", "J01", RoleJudge, "", 1}, // no mission
		{"aviral/judge", "J01", RoleJudge, "", 1},   // bare role
		{"aviral/", "AVI", RoleHuman, "", 0},        // empty profile: the user
		{"", "?  ", RoleUnknown, "", 0},             // nothing at all
		{"aviral/trooper-bus-store-007", "T07", RoleTrooper, "bus-store", 7},
		{"aviral/trooper-bus-store-0", "T00", RoleTrooper, "bus-store", 0},
		{"aviral/TROOPER-Bus-Store-1", "T01", RoleTrooper, "Bus-Store", 1},
		{"aviral/Commander", "COM", RoleCommander, "", 0},
		{"Aviral", "AVI", RoleHuman, "", 0},
		{"aviral/captain-bus-store-2", "CAP", RoleCaptain, "bus-store", 2}, // a captain is never numbered
		{"aviral/scout-x-12", "R12", RoleScout, "x", 12},
		{"aviral/editor", "EDI", RoleUnknown, "", 0},
		{"aviral/bus-store-1", "BUS", RoleUnknown, "", 0},
		{"aviral/x", "X  ", RoleUnknown, "", 0},
		{"aviral/--", "?  ", RoleUnknown, "", 0},
		{"a", "A  ", RoleHuman, "", 0},
		// Wide characters count two cells: take what fits in three, then pad.
		{"日本語", "日 ", RoleHuman, "", 0},
		{"aviral/日本-x", "日 ", RoleUnknown, "", 0},
		{"aviral/a日本", "A日", RoleUnknown, "", 0},
	} {
		badge, role, mission, n := RoleBadge(c.id)
		if lg.Width(badge) != badgeW {
			t.Errorf("RoleBadge(%q) = %q is not %d cells", c.id, badge, badgeW)
		}
		if badge != c.badge || role != c.role || mission != c.mission || n != c.n {
			t.Errorf("RoleBadge(%q) = %q %s %q %d, want %q %s %q %d", c.id, badge, role, mission, n, c.badge, c.role, c.mission, c.n)
		}
	}
}

// The badge is the avatar, three cells wide and left-aligned, in the role's
// colour; the thread summary stacks badges; the sidebar header shows the
// acting actor's badge and name.
func TestBadgesInAvatarsStackAndSidebar(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45, WithGraphics(env("TERM", "xterm-rex"), nil))
	selectSide(t, m, "# bus-store")
	main := mainColumn(m)
	for _, want := range []string{" CAP  captain-bus-store  ", " J01  judge-bus-store-1  ", " T01  trooper-bus-store-1  ", "CAP   J01   T01  4 replies"} {
		if !strings.Contains(main, want) {
			t.Fatalf("channel lacks %q:\n%s", want, main)
		}
	}
	frame := m.Render()
	for _, c := range []struct{ actor, badge, bg string }{
		{"aviral/judge-bus-store-1", "J01", bgSeq(m.pal.roleJudge)},
		{"aviral/captain-bus-store", "CAP", bgSeq(m.pal.roleCaptain)},
		{"aviral/trooper-bus-store-1", "T01", bgSeq(m.pal.roleTrooper)},
	} {
		av := m.avatar(c.actor)
		if ansi.Strip(av) != pillCapLeft+c.badge+pillCapRight || !strings.Contains(av, bgCode(c.bg)) || !strings.Contains(frame, av) {
			t.Fatalf("avatar %q is not a round pill on its role colour", c.badge)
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
	// Pills in a stack are one space apart; the count is one space after.
	if got := pillCaps.Replace(ansi.Strip(m.summary(it, 0, 80))); !strings.HasPrefix(got, " CAP   J01   T01   T02  +2 6 replies") {
		t.Fatalf("stack %q", got)
	}
	// Sidebar header: the badge and the name, for the human and a profile.
	if rows := sidebarRows(m); rows[1] != " AVI  aviral" {
		t.Fatalf("sidebar header %q", rows[1])
	}
	if !strings.Contains(m.Render(), m.badge("aviral")) || !strings.Contains(m.badge("aviral"), bgCode(bgSeq(m.pal.roleHuman))) {
		t.Fatal("the human's badge is not green")
	}
	cmdr := open(t, tempStore(t), "aviral/commander", 100, 24)
	if rows := sidebarRows(cmdr); rows[1] != " COM  commander" {
		t.Fatalf("commander's sidebar header %q", rows[1])
	}
	// The inbox uses the same avatars.
	press(m, "gi", "3")
	if main := mainColumn(m); !strings.Contains(main, " COM  commander-dotfiles") {
		t.Fatalf("the inbox lacks the badge avatar:\n%s", main)
	}
}

// The task row's state fact and the card's owner, holder and history carry
// the badge before the long name.
func TestBadgesInTasks(t *testing.T) {
	m, _, _ := tasksAt(t, 160, 45)
	row := rowOf(t, m, "S03 CLI verbs")
	if !strings.Contains(row, " T01  trooper-bus-store-1 · 9:32 left") {
		t.Fatalf("task row %q", row)
	}
	claim := &TaskClaim{Until: time.Now().Add(time.Hour)}
	if !strings.Contains(m.Render(), m.badge("aviral/trooper-bus-store-1")+" "+m.bMuted().Render("trooper-bus-store-1 · ")+m.leaseStyle(claim, time.Now()).Render("9:32 left")) {
		t.Fatal("the row's badge is not styled")
	}
	selectTask(t, m, "dotfiles/bus-store/S03")
	press(m, "enter")
	pane := threadColumn(m)
	for _, want := range []string{"◉ claimed · by  T01  trooper-bus-store-1", "· 9:32 left", "owner   AVI  aviral", " CAP  task created by", " T01  task claimed by"} {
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
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/judge-bus-store-1", Text: "mine"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "ana/judge-bus-store-2", Text: "hers"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "ana", Text: "ana herself"})
	m := open(t, s, "aviral/commander", 160, 45)
	selectSide(t, m, "# bus-store")
	main := mainColumn(m)
	for _, want := range []string{"J01  judge-bus-store-1  ", "J02  judge-bus-store-2 via ana  ", "ANA  ana  "} {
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
	t.Parallel()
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
	// Captains get it too; humans and a bare commander never.
	if missionSuffix("aviral/captain-x", "general") != " · x" || missionSuffix("aviral/captain-x", "m/r/x") != "" ||
		missionSuffix("aviral/commander", "general") != "" || missionSuffix("aviral", "general") != "" {
		t.Fatal("missionSuffix for captain, commander or human")
	}
	// A repo's commander names its repo outside that repo's channels only.
	for ch, want := range map[string]string{
		"general": " · dotfiles", "commander": " · dotfiles", "m/other/x": " · dotfiles", "m/dotfilesx/y": " · dotfiles",
		"m/dotfiles": "", "m/dotfiles/bus-store": "",
	} {
		if got := missionSuffix("aviral/commander-dotfiles", ch); got != want {
			t.Errorf("commander-dotfiles in %s: %q, want %q", ch, got, want)
		}
	}
}

// bgCode is a background's SGR parameters, as they show inside a combined
// sequence such as bold, foreground and background together.
func bgCode(seq string) string { return strings.TrimSuffix(strings.TrimPrefix(seq, "\x1b["), "m") }

// Round pills are for alerts and users; every other chip is a half-block
// tag. Both are the text plus two end cells drawn in the fill colour as
// ink, with no background of their own.
func TestPillAndTagShapes(t *testing.T) {
	m := seeded(t, 120, 40, WithGraphics(env("TERM_PROGRAM", "ghostty"), nil))
	for _, c := range []struct {
		name, s, want string
	}{
		{"pill", m.pill(m.pal.roleCaptain, m.pal.pillText, true, "CAP"), pillCapLeft + "CAP" + pillCapRight},
		{"tag", m.tag(m.pal.solid, m.pal.accent, false, "S01"), tagEndLeft + "S01" + tagEndRight},
	} {
		if got := ansi.Strip(c.s); got != c.want || lg.Width(c.s) != 5 {
			t.Fatalf("%s %q: want its ends around the text, 5 cells", c.name, got)
		}
		bgs := cellBgs(c.s)[0]
		if bgs[0] != "" || bgs[len(bgs)-1] != "" || bgs[1] == "" {
			t.Fatalf("%s backgrounds %q: want the fill on the text only", c.name, bgs)
		}
	}
	if !strings.HasPrefix(m.tag(m.pal.solid, m.pal.accent, false, "S01"), m.pal.fg(m.pal.solid).Render(tagEndLeft)) {
		t.Fatal("the tag's end is not in the fill colour")
	}
	// Alerts and users are pills; labels and chips are tags.
	frame := ansi.Strip(m.Render())
	for _, want := range []string{pillCapLeft + "AVI" + pillCapRight, pillCapLeft + strconv.Itoa(m.threadsUnread) + pillCapRight} {
		if !strings.Contains(frame, want) {
			t.Fatalf("frame lacks the pill %q", want)
		}
	}
	press(m, "ctrl+h")
	selectSide(t, m, "# bus-store")
	press(m, "enter")
	if frame := ansi.Strip(m.Render()); !strings.Contains(frame, tagEndLeft+"S01"+tagEndRight) || strings.Contains(frame, pillCapLeft+"S01") {
		t.Fatal("a step label is not a half-block tag")
	}
}
