package holotable

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func shownLabels(m *Model) []string {
	var out []string
	for _, t := range m.jump.shown {
		out = append(out, t.label)
	}
	return out
}

func itemIDs(m *Model) []int64 {
	var out []int64
	for _, it := range m.items {
		out = append(out, it.msg.ID)
	}
	return out
}

func TestS05FuzzyScoreRanksRunsAndWordStarts(t *testing.T) {
	t.Parallel()
	if fuzzyScore("xyz", "#general") >= 0 || fuzzyScore("gnrl", "#general") < 0 {
		t.Fatal("fuzzy matching must be an in-order subsequence")
	}
	// A run beats scattered letters; a word start beats a mid-word hit; a
	// shorter label wins a tie.
	if fuzzyScore("ops", "#ops") <= fuzzyScore("ops", "#o-p-s") {
		t.Fatal("consecutive letters should outrank a scattered match")
	}
	if fuzzyScore("bs", "#m/dotfiles/bus-store") <= fuzzyScore("bs", "#jobs") {
		t.Fatal("word starts should outrank mid-word letters")
	}
	if fuzzyScore("gen", "#general") <= fuzzyScore("gen", "#general-chat") {
		t.Fatal("a shorter label should win a tie")
	}
	all := []jumpTarget{{label: "Inbox"}, {label: "#jobs"}, {label: "#m/dotfiles/bus-store"}, {label: "@bob/scout"}}
	// Both word-start matches beat #jobs; the shorter of them goes first.
	got := rankJump(all, "bs")
	if len(got) != 3 || got[0].label != "@bob/scout" || got[1].label != "#m/dotfiles/bus-store" || got[2].label != "#jobs" {
		t.Fatalf("rank: %+v", got)
	}
	if got := rankJump(all, ""); len(got) != 4 || got[0].label != "Inbox" {
		t.Fatal("an empty query keeps every target in list order")
	}
}

func TestS05JumpRankingAndSelection(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	post(t, s, bus.PostInput{Channel: "jobs", Author: "other", Text: "queue"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "other", Text: "store"})
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/commander", Text: "ops"})
	m := open(t, s, "aviral", 160, 45)
	press(m, "ctrl+k")
	if m.mode != ModeJump || !slices.Contains(shownLabels(m), "@aviral/commander") || shownLabels(m)[0] != "Inbox" {
		t.Fatalf("ctrl+k should list views, channels and actors: %v", shownLabels(m))
	}
	press(m, "bs")
	if got := shownLabels(m); got[0] != "#m/dotfiles/bus-store" || got[1] != "#jobs" {
		t.Fatalf("ranking: %v", got)
	}
	if !strings.Contains(mainColumn(m), "#m/dotfiles/bus-store") {
		t.Fatal("the jump list is not drawn")
	}
	press(m, "down", "enter") // the second match
	if m.mode != ModeNormal || m.view != (view{kind: entryChannel, path: "jobs"}) || m.focus != PaneMain {
		t.Fatalf("enter opened %s", m.Location())
	}
	press(m, "ctrl+p", "tsk", "enter")
	if m.view.kind != entryTasks {
		t.Fatalf("ctrl+p jump to Tasks: %s", m.Location())
	}
	press(m, "ctrl+o")
	if m.view.path != "jobs" {
		t.Fatal("a jump goes on the ctrl+o history")
	}
	press(m, "ctrl+k", "zzzz", "enter", "esc")
	if m.mode != ModeNormal || m.view.path != "jobs" {
		t.Fatal("no match: enter does nothing and esc closes")
	}
	// g i and g t go to the inbox and tasks; g c focuses the channels, on
	// the last one, to pick from with j/k and enter.
	press(m, "gi")
	if m.view.kind != entryInbox {
		t.Fatal("g i")
	}
	press(m, "gt")
	if m.view.kind != entryTasks {
		t.Fatal("g t")
	}
	press(m, "gc")
	if m.focus != PaneSidebar || m.side[m.sideCur].path != "jobs" || m.view.path != "jobs" || m.engaged {
		t.Fatalf("g c: focus %s, cursor %+v, view %s", m.focus, m.side[m.sideCur], m.Location())
	}
	press(m, "j")
	if m.focus != PaneSidebar || m.side[m.sideCur].kind != entryChannel || m.side[m.sideCur].path == "jobs" {
		t.Fatalf("j after g c should pick the next channel: %+v", m.side[m.sideCur])
	}
	press(m, "k", "enter")
	if m.focus != PaneMain || m.view.path != "jobs" || !m.engaged {
		t.Fatalf("enter after g c opens the channel: %s", m.Location())
	}
	// A thread opened earlier is a recent thread target.
	press(m, "enter", "gi", "ctrl+k", "thread 2 in")
	if got := shownLabels(m); got[0] != "thread 2 in #jobs" {
		t.Fatalf("recent thread ranking: %v", got)
	}
	press(m, "enter")
	if m.view.path != "jobs" || !m.threadOpen || len(m.thread) == 0 {
		t.Fatalf("thread jump: %s, open %v", m.Location(), m.threadOpen)
	}
	// An actor filters the view by that author.
	press(m, "ctrl+k", "commander")
	if got := shownLabels(m); got[0] != "@aviral/commander" {
		t.Fatalf("actor ranking: %v", got)
	}
	press(m, "enter")
	if len(m.msgChips) != 1 || m.msgChips[0] != (chip{"by", "aviral/commander"}) {
		t.Fatalf("actor jump chips: %+v", m.msgChips)
	}
}

func TestS05FilterTokensNarrowTheView(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	release := post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "Release is ready", Labels: map[string]string{"kind": "release"}})
	decision := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/commander", Text: "Decision: ship it", Labels: map[string]string{"kind": "decision"}})
	plainRoot := post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "lunch?"})
	post(t, s, bus.PostInput{Re: plainRoot.ID, Author: "aviral/commander", Text: "release notes later"})
	m := open(t, s, "aviral", 160, 45)
	all := []int64{release.ID, decision.ID, plainRoot.ID}
	if !slices.Equal(itemIDs(m), all) {
		t.Fatalf("unfiltered: %v", itemIDs(m))
	}
	for _, tc := range []struct {
		input string
		want  []int64
	}{
		{"by:other", []int64{release.ID, plainRoot.ID}},
		{"by:aviral/commander", []int64{decision.ID, plainRoot.ID}}, // a matching reply keeps its root
		{"label:kind=release", []int64{release.ID}},
		{"label:kind", []int64{release.ID, decision.ID}},
		{"text:Release is", []int64{release.ID}}, // words after text: are one phrase
		{"by:other label:kind=release", []int64{release.ID}},
	} {
		press(m, "esc", "/", tc.input, "enter")
		if m.mode != ModeNormal || !slices.Equal(itemIDs(m), tc.want) {
			t.Fatalf("/%s: got %v, want %v (chips %+v, flash %q)", tc.input, itemIDs(m), tc.want, m.msgChips, m.flash)
		}
	}
	if !strings.Contains(strings.Join(plain(m), "\n"), "kind=release") {
		t.Fatal("the filter's chips are not shown")
	}
	press(m, "x")
	if !slices.Equal(itemIDs(m), []int64{release.ID, plainRoot.ID}) {
		t.Fatalf("x should drop the last chip: %v", itemIDs(m))
	}
	press(m, "esc")
	if len(m.msgChips) != 0 || !slices.Equal(itemIDs(m), all) {
		t.Fatal("esc clears the filter")
	}
	press(m, "/", "nope:x", "enter")
	if len(m.msgChips) != 0 || !strings.Contains(m.flash, "by: label: text:") {
		t.Fatalf("an unknown token is refused: %q", m.flash)
	}

	// The inbox takes reason:, which goes to the port's inbox query.
	ctx := context.Background()
	if err := s.Follow(ctx, "aviral", bus.FollowTarget{Channel: "ops"}); err != nil {
		t.Fatal(err)
	}
	mention := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "@aviral look", Mentions: []string{"aviral"}, Reserved: true, Labels: map[string]string{"mission.reason": bus.ReasonDecision}})
	channel := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/commander", Text: "ops note", Mentions: []string{"aviral"}, Reserved: true, Labels: map[string]string{"kind": "release", "mission.reason": bus.ReasonFailure}})
	press(m, "gi")
	if len(m.items) != 2 {
		t.Fatalf("inbox: %v", itemIDs(m))
	}
	press(m, "/", "reason:decision", "enter")
	if !slices.Equal(itemIDs(m), []int64{mention.ID}) {
		t.Fatalf("reason: %v", itemIDs(m))
	}
	press(m, "esc", "/", "by:aviral/commander", "enter")
	if !slices.Equal(itemIDs(m), []int64{channel.ID}) {
		t.Fatalf("inbox by: %v", itemIDs(m))
	}
	press(m, "esc", "/", "label:kind=release", "enter")
	if !slices.Equal(itemIDs(m), []int64{channel.ID}) {
		t.Fatalf("inbox label: %v", itemIDs(m))
	}
	press(m, "esc", "/", "text:look", "enter")
	if !slices.Equal(itemIDs(m), []int64{mention.ID}) {
		t.Fatalf("inbox text: %v", itemIDs(m))
	}
	press(m, "esc", "/", "reason:bogus", "enter")
	if len(m.msgChips) != 0 {
		t.Fatal("a bad reason is refused")
	}
	press(m, "/", "by:other", "enter", "gt", "gi")
	if len(m.msgChips) != 0 || len(m.items) != 2 {
		t.Fatal("a filter belongs to its view: leaving drops it")
	}
}

func TestS05ProfileSwitchChangesUnreadAndInbox(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "from aviral"})
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral", Text: "ops from aviral"})
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/commander", Text: "hello"})
	mention := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral", Text: "@commander review", Mentions: []string{"aviral/commander"}})
	m := open(t, s, "aviral", 160, 45)
	unread := func(path string) int64 {
		for _, r := range m.side {
			if r.kind == entryChannel && r.path == path {
				return r.unread
			}
		}
		return -1
	}
	if m.inbox != 0 || unread("ops") != 1 {
		t.Fatalf("aviral: inbox %d, ops %d", m.inbox, unread("ops"))
	}
	press(m, "ctrl+a")
	if m.mode != ModeJump || !slices.Contains(shownLabels(m), "aviral/commander") || slices.Contains(shownLabels(m), "aviral") {
		t.Fatalf("ctrl+a lists the other actors: %v", shownLabels(m))
	}
	press(m, "commander")
	if got := shownLabels(m); len(got) != 1 || got[0] != "aviral/commander" {
		t.Fatalf("a known actor is not offered as new: %v", got)
	}
	press(m, "enter")
	if m.actor != "aviral/commander" || m.inbox != 1 || unread("general") != 1 || unread("ops") != 2 {
		t.Fatalf("after the switch: actor %s, inbox %d, general %d, ops %d", m.actor, m.inbox, unread("general"), unread("ops"))
	}
	if !strings.Contains(sidebarRows(m)[1], "commander") || !strings.Contains(statusRow(m), "acting as aviral/commander") {
		t.Fatalf("the sidebar header and status follow the switch: %q / %q", sidebarRows(m)[1], statusRow(m))
	}
	press(m, "gi")
	if !slices.Equal(itemIDs(m), []int64{mention.ID}) {
		t.Fatalf("the inbox follows the switch: %v", itemIDs(m))
	}
	// A typed name is a new profile of the acting user.
	press(m, "ctrl+a", "scout")
	got := shownLabels(m)
	if got[len(got)-1] != "new profile aviral/scout" {
		t.Fatalf("typed profile: %v", got)
	}
	press(m, "up") // a no-op at the top keeps the selection in range
	for range got {
		press(m, "down")
	}
	press(m, "enter")
	if m.actor != "aviral/scout" || m.inbox != 0 {
		t.Fatalf("new profile: %s, inbox %d", m.actor, m.inbox)
	}
}

func TestS05YankWritesOSC52(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "root"})
	reply := post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "reply"})
	m := open(t, s, "aviral", 160, 45)
	osc := func(text string) string {
		return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\a"
	}
	press(m, "esc")
	if got := collectRaw(m, m.key(keyMsgs("y")[0])); got != osc("1") {
		t.Fatalf("y: %q", got)
	}
	if got := collectRaw(m, m.key(keyMsgs("y")[0])); got != osc("mission read 1") {
		t.Fatalf("y y: %q", got)
	}
	if m.flash != "yanked mission read 1" {
		t.Fatalf("flash: %q", m.flash)
	}
	// A third y starts over: the id again.
	if got := collectRaw(m, m.key(keyMsgs("y")[0])); got != osc("1") {
		t.Fatalf("y y y: %q", got)
	}
	m.pending = ""
	press(m, "enter", "j") // the thread pane, its reply selected
	if got := collectRaw(m, m.key(keyMsgs("y")[0])); m.focus != PaneThread || got != osc("2") || reply.ID != 2 {
		t.Fatalf("y in the thread: %q", got)
	}
}

func TestS05RestoresLastViewPerActor(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral", Text: "ops"})
	t.Setenv(StateEnv, filepath.Join(t.TempDir(), "holotable.json"))
	m := open(t, s, "aviral", 160, 45)
	press(m, "ctrl+k", "ops", "enter", "gi")
	if st, _ := loadActorState(m.statePath, "aviral"); st.View != "inbox" || st.Last != "ops" {
		t.Fatalf("saved: %+v", st)
	}
	again := openIdle(t, s, "aviral", 160, 45)
	if again.view.kind != entryInbox {
		t.Fatalf("restored %s, want inbox", again.Location())
	}
	press(again, "gc")
	if again.focus != PaneSidebar || again.side[again.sideCur].path != "ops" {
		t.Fatal("g c puts the cursor on the saved last channel")
	}
	press(again, "enter") // opening it, not the preview, saves it
	// The last view is per actor: another profile opens its own.
	other := openIdle(t, s, "aviral/commander", 160, 45)
	if other.view.path != "general" {
		t.Fatalf("other actor restored %s", other.Location())
	}
	press(other, "gt")
	tasks := openIdle(t, s, "aviral/commander", 160, 45)
	if tasks.view.kind != entryTasks {
		t.Fatalf("tasks not restored: %s", tasks.Location())
	}
	// Switching profile opens that actor's saved place.
	press(again, "ctrl+a", "commander", "enter")
	if again.actor != "aviral/commander" || again.view.kind != entryTasks {
		t.Fatalf("switch restored %s", again.Location())
	}
	if again2 := openIdle(t, s, "aviral", 160, 45); again2.view.path != "ops" {
		t.Fatalf("aviral's channel view: %s", again2.Location())
	}
}

func TestS05JumpAndFilterFitAt80x24(t *testing.T) {
	t.Parallel()
	m := seeded(t, 100, 24)
	press(m, "ctrl+k")
	assertFrame(t, m, 100, 24)
	press(m, "esc", "/", "text:Reminder: label", "enter")
	assertFrame(t, m, 100, 24)
	if len(m.msgChips) != 1 || len(m.items) == 0 {
		t.Fatalf("seeded text filter: chips %+v, %d rows", m.msgChips, len(m.items))
	}
	press(m, "ctrl+a")
	assertFrame(t, m, 100, 24)
}
