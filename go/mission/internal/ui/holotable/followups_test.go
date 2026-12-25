package holotable

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

// 3a: a post that arrives while the actor watches the bottom of a read
// channel gets no New divider; one that arrives out of sight does.
func TestNoNewDividerForPostsWatchedArriving(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	var last bus.Message
	for i := range 30 {
		last = post(t, s, bus.PostInput{Channel: "general", Author: []string{"aviral/captain", "aviral/trooper"}[i%2], Text: fmt.Sprintf("root %d", i)})
	}
	if err := s.SetReadPosition(context.Background(), "aviral", "general", last.ID); err != nil {
		t.Fatal(err)
	}
	m := open(t, s, "aviral", 100, 24)
	if strings.Contains(mainColumn(m), " New ") || !m.watchingBottom() {
		t.Fatalf("setup: a read channel at its bottom:\n%s", mainColumn(m))
	}
	live := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/judge", Text: "arrives while watched"})
	drain(m, func() tea.Msg { return liveMsg{head: live.ID} })
	if !strings.Contains(mainColumn(m), "arrives while watched") {
		t.Fatalf("the live post is not drawn:\n%s", mainColumn(m))
	}
	if strings.Contains(mainColumn(m), " New ") {
		t.Fatalf("a post watched arriving got a New divider:\n%s", mainColumn(m))
	}
	// Scrolled up, the next post arrives out of sight: it is new.
	press(m, "gg")
	away := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/judge", Text: "arrives out of sight"})
	drain(m, func() tea.Msg { return liveMsg{head: away.ID} })
	press(m, "G")
	rows := strings.Split(mainColumn(m), "\n")
	at := -1
	for i, r := range rows {
		if strings.Contains(r, "─ New ") {
			at = i
		}
	}
	if at < 0 || !strings.Contains(strings.Join(rows[at:], "\n"), "arrives out of sight") || strings.Contains(strings.Join(rows[at:], "\n"), "arrives while watched") {
		t.Fatalf("the New divider is not above the post that arrived out of sight:\n%s", mainColumn(m))
	}
}

// 3b: at 80x24 the thread pane wraps at word boundaries, a mention longer
// than the line sits on its own line truncated with … inside its pill, and
// the header keeps the reply count, truncating the channel name first.
func TestNarrowThreadKeepsMentionsAndCount(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ch := "m/dotfiles/a-long-holotable-channel"
	// Mentions resolve to actors the bus knows.
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/judge-a-very-long-mission-name-1", Text: "here"})
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/judge-x-1", Text: "here"})
	r := post(t, s, bus.PostInput{Channel: ch, Author: "aviral/captain-x", Text: "root"})
	post(t, s, bus.PostInput{Re: r.ID, Author: "aviral/captain-x", Text: "over to @judge-x-1 and @judge-a-very-long-mission-name-1 now",
		Mentions: []string{"aviral/judge-x-1", "aviral/judge-a-very-long-mission-name-1"}})
	m := open(t, s, "aviral", 80, 24)
	selectSide(t, m, "# "+channelName(ch))
	press(m, "enter", "enter")
	_ = assertFrame(t, m, 80, 24)
	pane := threadColumn(m)
	// The thread's subtitle is gone (round 2); its count stays whole in the
	// replies rule.
	if !strings.Contains(pane, " 1 reply ─") {
		t.Fatalf("the thread lost its reply count:\n%s", pane)
	}
	if !strings.Contains(pane, "@judge-x-1") {
		t.Fatalf("a mention that fits was split:\n%s", pane)
	}
	cut := regexp.MustCompile(`(?m)^│\s+@judge-a-ver\S*…\s*$`)
	if !cut.MatchString(pane) {
		t.Fatalf("the long mention is not on its own line, truncated:\n%q", pane)
	}
	// The truncated mention keeps its pill, … included.
	frame := m.Render()
	_, _, threadW := m.columns()
	textW := threadW - 1 - gutter(threadW-1) - 1
	// The cut leaves room for the pill's two round ends.
	pill := m.mentionPill(false, ansi.Truncate("@judge-a-very-long-mission-name-1", textW-2, "…"))
	if !strings.Contains(frame, pill) {
		t.Fatalf("the truncated mention has no pill: want %q", pill)
	}
	if !strings.Contains(frame, m.mentionPill(false, "@judge-x-1")) {
		t.Fatal("the mention that fits has no pill")
	}
	// wrapWords itself.
	got := wrapWords("say @judge-a-very-long-mission-name-1 then", 12)
	if strings.Join(got, "|") != "say|@judge-a-ve…|then" {
		t.Fatalf("wrapWords: %q", got)
	}
	// The main header keeps its counts and cuts the path first.
	press(m, "esc")
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 24})
	if p := plain(m)[3]; !strings.Contains(p, "1 thread · 2 messages") || !strings.Contains(p, "…") {
		t.Fatalf("main header %q", p)
	}
}

// 3c: startup opens the saved last channel, else #general even when its
// section is folded, and never another channel it would mark read.
func TestStartupOpensSavedOrGeneral(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "holotable.json")
	t.Setenv(StateEnv, statePath)
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "read"})
	post(t, s, bus.PostInput{Channel: "commander", Author: "aviral/commander", Text: "unread"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/captain-bus-store", Text: "unread too"})
	if err := saveActorState(statePath, "aviral", actorState{Folded: []string{channelsSection}}); err != nil {
		t.Fatal(err)
	}
	m := open(t, s, "aviral", 120, 40)
	if m.Location() != "#general" {
		t.Fatalf("startup with Channels folded opened %s", m.Location())
	}
	if _, ok := sideLine(m, "# general"); !ok {
		t.Fatal("the open #general is not listed in its folded section")
	}
	if channelUnread(t, s, "aviral", "commander") != 1 {
		t.Fatal("startup marked #commander")
	}
	// Hovering a channel is not choosing it: nothing is saved, and the
	// next start opens #general again, marking nothing in bus-store.
	selectSide(t, m, "# bus-store")
	if st, _ := loadActorState(statePath, "aviral"); st.Last == "m/dotfiles/bus-store" {
		t.Fatal("a hovered channel was saved as last")
	}
	if hovered := openIdle(t, s, "aviral", 120, 40); hovered.Location() != "#general" {
		t.Fatalf("after a hover, startup opened %s", hovered.Location())
	}
	if channelUnread(t, s, "aviral", "m/dotfiles/bus-store") != 1 {
		t.Fatal("a hovered channel was marked")
	}
	// Choosing it with enter saves it; the next start opens it.
	press(m, "enter")
	again := open(t, s, "aviral", 120, 40)
	if again.Location() != "#m/dotfiles/bus-store" {
		t.Fatalf("startup opened %s, want the saved last channel", again.Location())
	}
	// With no #general and nothing saved, startup opens the inbox.
	t.Setenv(StateEnv, filepath.Join(t.TempDir(), "fresh.json"))
	s2 := tempStore(t)
	post(t, s2, bus.PostInput{Channel: "ops", Author: "aviral/captain", Text: "unread"})
	bare := open(t, s2, "aviral", 120, 40)
	if bare.Location() != "inbox" || channelUnread(t, s2, "aviral", "ops") != 1 {
		t.Fatalf("startup opened %s and left ops at %d unread", bare.Location(), channelUnread(t, s2, "aviral", "ops"))
	}
}

// 3d: fold keys that name no section are dropped from holotable.json.
func TestStaleFoldKeysArePruned(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "holotable.json")
	t.Setenv(StateEnv, statePath)
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles/a", Author: "aviral", Text: "hi"})
	if err := saveActorState(statePath, "aviral", actorState{Folded: []string{"m/dotfiles", "m/gone", "#old"}}); err != nil {
		t.Fatal(err)
	}
	m := open(t, s, "aviral", 120, 40)
	if m.folded["m/gone"] || m.folded["#old"] || !m.folded["m/dotfiles"] {
		t.Fatalf("folded %v", m.folded)
	}
	st, err := loadActorState(statePath, "aviral")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(st.Folded, ",") != "m/dotfiles" {
		t.Fatalf("saved folds %v", st.Folded)
	}
	data, _ := os.ReadFile(statePath)
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
}

// 3e: the thread pane has day dividers, and under them a header shows the
// clock time only.
func TestThreadDayDividers(t *testing.T) {
	t.Parallel()
	m := emptyGeneral(t, 160, 45)
	yesterday := time.Now().AddDate(0, 0, -1)
	today := time.Now().Add(-time.Minute)
	r := bus.Message{ID: 1, Channel: "general", Author: "aviral/captain-x", Text: "yesterday's root", CreatedAt: yesterday}
	inject(m, 10, item{msg: r, replies: 2})
	m.threadOpen, m.threadID = true, 1
	m.Update(threadMsg{seq: m.seq + 1000, id: 1, msgs: []bus.Message{
		r,
		{ID: 2, Re: 1, Channel: "general", Author: "aviral/judge-x-1", Text: "late that day", CreatedAt: yesterday.Add(time.Second)},
		{ID: 3, Re: 1, Channel: "general", Author: "aviral/judge-x-1", Text: "the next morning", CreatedAt: today},
	}})
	var labels []string
	rule := regexp.MustCompile(`^─+ (\S+) ─+$`)
	pane := threadColumn(m)
	for _, row := range strings.Split(pane, "\n") {
		if r := rule.FindStringSubmatch(strings.TrimSpace(strings.TrimPrefix(row, "│"))); r != nil {
			labels = append(labels, r[1])
		}
	}
	if strings.Join(labels, "|") != "Yesterday|Today" {
		t.Fatalf("thread dividers %q:\n%s", labels, pane)
	}
	if !strings.Contains(pane, "captain-x · x  "+hhmm(yesterday)) || strings.Contains(pane, yesterday.Format("Jan 2")) {
		t.Fatalf("a header under Yesterday shows the date:\n%s", pane)
	}
	// The reply after the day changes starts a new group under its divider.
	if !strings.Contains(pane, "judge-x-1 · x  "+hhmm(today)) {
		t.Fatalf("the next day's reply has no header:\n%s", pane)
	}
}
