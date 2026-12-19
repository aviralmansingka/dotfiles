package holotable

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

// TestMain doubles as the second process of TestLivePostFromAnotherProcess:
// with HOLOTABLE_TEST_POST set, the test binary posts one message to that
// store and exits.
func TestMain(m *testing.M) {
	if path := os.Getenv("HOLOTABLE_TEST_POST"); path != "" {
		os.Exit(postFromEnv(path))
	}
	os.Exit(m.Run())
}

func postFromEnv(path string) int {
	ctx := context.Background()
	s, err := sqlitebus.Open(ctx, path, blobstore.Dir(path+".files"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer s.Close()
	re, _ := strconv.ParseInt(os.Getenv("HOLOTABLE_TEST_RE"), 10, 64)
	_, err = s.Post(ctx, bus.PostInput{
		Channel: os.Getenv("HOLOTABLE_TEST_CHANNEL"), Re: re,
		Author: os.Getenv("HOLOTABLE_TEST_AUTHOR"), Text: os.Getenv("HOLOTABLE_TEST_TEXT"),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func post(t *testing.T, s bus.Store, in bus.PostInput) bus.Message {
	t.Helper()
	res, err := s.Post(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return res.Message
}

// sideRow finds the sidebar row whose text contains label.
func sideLine(m *Model, label string) (string, bool) {
	for _, row := range sidebarRows(m) {
		if strings.Contains(row, label) {
			return row, true
		}
	}
	return "", false
}

// selectSide moves the sidebar cursor with j from the top until the cursor
// row's label is label.
func selectSide(t *testing.T, m *Model, label string) {
	t.Helper()
	press(m, "ctrl+h")
	for m.focus != PaneSidebar {
		press(m, "ctrl+h")
	}
	press(m, "gg")
	for range len(m.side) {
		if m.side[m.sideCur].label == label {
			return
		}
		press(m, "j")
	}
	t.Fatalf("no sidebar row %q", label)
}

func TestTreeFoldingPersistsPerActor(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state", "holotable.json")
	t.Setenv(StateEnv, statePath)
	s := tempStore(t)
	for _, ch := range []string{"general", "m/dotfiles/alpha", "m/dotfiles/beta", "m/other/one"} {
		post(t, s, bus.PostInput{Channel: ch, Author: "aviral", Text: "hello " + ch})
	}
	for range 3 {
		post(t, s, bus.PostInput{Channel: "m/dotfiles/alpha", Author: "aviral/captain", Text: "news"})
	}
	m := open(t, s, "aviral", 120, 40)

	selectSide(t, m, "dotfiles")
	if m.Location() != "#general" {
		t.Fatalf("selecting a section header opened %s", m.Location())
	}
	press(m, "enter")
	if _, ok := sideLine(m, "# beta"); ok {
		t.Fatalf("enter did not fold dotfiles:\n%s", strings.Join(sidebarRows(m), "\n"))
	}
	// A folded section still lists its unread channels, as Slack does.
	if row, ok := sideLine(m, "# alpha"); !ok || !strings.HasSuffix(row, " 3") {
		t.Fatalf("folded dotfiles hid its unread #alpha:\n%s", strings.Join(sidebarRows(m), "\n"))
	}
	if row, _ := sideLine(m, "dotfiles"); !strings.Contains(row, "▸ dotfiles") {
		t.Fatalf("folded section row %q: want ▸", row)
	}
	press(m, "z", "a")
	if _, ok := sideLine(m, "# beta"); !ok {
		t.Fatalf("za did not unfold dotfiles:\n%s", strings.Join(sidebarRows(m), "\n"))
	}
	press(m, "j")
	if m.side[m.sideCur].label != "# alpha" {
		t.Fatalf("cursor on %q, want # alpha", m.side[m.sideCur].label)
	}
	// za on a channel folds its section and moves the cursor to the header;
	// the open channel stays listed.
	press(m, "za")
	if m.side[m.sideCur].label != "dotfiles" || !m.side[m.sideCur].folded {
		t.Fatalf("za on a channel: cursor on %q", m.side[m.sideCur].label)
	}
	if _, ok := sideLine(m, "# beta"); ok {
		t.Fatal("za did not fold dotfiles")
	}
	if _, ok := sideLine(m, "# alpha"); !ok {
		t.Fatal("folding hid the open channel")
	}
	if _, ok := sideLine(m, "# one"); !ok {
		t.Fatal("folding dotfiles hid another repo's section")
	}

	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Actors map[string]struct{ Folded []string } `json:"actors"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if got := file.Actors["aviral"].Folded; len(got) != 1 || got[0] != "m/dotfiles" {
		t.Fatalf("saved fold state %v in\n%s", got, data)
	}

	// The fold comes back for the same actor and not for another.
	again := open(t, s, "aviral", 120, 40)
	if row, ok := sideLine(again, "dotfiles"); !ok || !strings.Contains(row, "▸") {
		t.Fatalf("fold state not restored:\n%s", strings.Join(sidebarRows(again), "\n"))
	}
	if _, ok := sideLine(again, "# beta"); ok {
		t.Fatal("the restored fold still lists a read channel")
	}
	other := open(t, s, "aviral/captain", 120, 40)
	if _, ok := sideLine(other, "# beta"); !ok {
		t.Fatal("another actor inherited the fold")
	}

	// The Channels section folds too, under its own key.
	selectSide(t, other, "Channels")
	press(other, "enter")
	if row, _ := sideLine(other, "Channels"); !strings.Contains(row, "▸ Channels") {
		t.Fatalf("Channels did not fold: %q", row)
	}
	data, _ = os.ReadFile(statePath)
	if !strings.Contains(string(data), `"aviral/captain"`) || !strings.Contains(string(data), `"aviral"`) || !strings.Contains(string(data), channelsSection) {
		t.Fatalf("one actor's save dropped the other's, or Channels was not saved:\n%s", data)
	}
}

func TestUnreadCountsAndReadingToTheBottom(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ctx := context.Background()
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "mine, so not unread"})
	for i := range 12 {
		// Alternating authors: each root is a group of its own.
		author := []string{"aviral/captain", "aviral/trooper"}[i%2]
		post(t, s, bus.PostInput{Channel: "ops", Author: author, Text: fmt.Sprintf("ops update %d", i+1)})
	}
	root := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain", Text: "question for the room"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/trooper", Text: "answer one"})
	last := post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/judge", Text: "answer two"})
	post(t, s, bus.PostInput{Channel: "zeta", Author: "aviral/judge", Text: "over here"})

	m := open(t, s, "aviral", 100, 24)
	if m.Location() != "#general" {
		t.Fatalf("opened %s", m.Location())
	}
	// The badge counts unread roots only (C01): 13, not the 15 messages.
	if row, _ := sideLine(m, "# ops"); !strings.HasSuffix(row, " 13") {
		t.Fatalf("ops row %q: want 13 unread roots", row)
	}
	if row, _ := sideLine(m, "# general"); strings.ContainsAny(row, "0123456789") {
		t.Fatalf("general row %q shows unread for the actor's own post", row)
	}

	press(m, "]")
	if m.Location() != "#ops" {
		t.Fatalf("] opened %s, want #ops", m.Location())
	}
	// The cursor starts on the first unread thread. Only the roots on screen
	// are seen, so the position advances over them and no further.
	frame := strings.Join(assertFrame(t, m, 100, 24), "\n")
	if m.mainCur != 0 || !strings.Contains(frame, "─ New ") {
		t.Fatalf("ops opened at row %d without the New divider:\n%s", m.mainCur, frame)
	}
	shown := readPosition(t, s, "aviral", "ops")
	if shown == 0 || shown >= root.ID {
		t.Fatalf("after opening, read position %d: want past the roots on screen, before %d", shown, root.ID)
	}

	// G reads every root it passes, drawn or not (C01); the unseen replies
	// do not hold the position back, so it reaches the newest message.
	press(m, "G")
	if got := readPosition(t, s, "aviral", "ops"); got != last.ID {
		t.Fatalf("after G: position %d, want %d", got, last.ID)
	}
	if row, _ := sideLine(m, "# ops"); strings.ContainsAny(row, "0123456789") {
		t.Fatalf("ops row %q: replies are not channel unread", row)
	}
	// The thread still says its replies are new until they are drawn.
	if !strings.Contains(mainColumn(m), "2 new") {
		t.Fatalf("the root with unseen replies does not say so:\n%s", mainColumn(m))
	}
	press(m, "enter")
	if strings.Contains(mainColumn(m), "2 new") {
		t.Fatalf("the replies were drawn but still count as new:\n%s", mainColumn(m))
	}
	_ = ctx

	// [ and ] walk the channels with unread, wrapping, and skip read ones.
	press(m, "q", "]")
	if m.Location() != "#zeta" {
		t.Fatalf("] from ops opened %s", m.Location())
	}
	press(m, "[")
	if m.Location() != "#zeta" || !strings.Contains(statusRow(m), "no other channel has unread") {
		t.Fatalf("[ with zeta read: at %s, status %q", m.Location(), statusRow(m))
	}
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain", Text: "ping"})
	drain(m, func() tea.Msg { return liveMsg{head: 1 << 40} }) // what the live follow delivers
	press(m, "[")
	if m.Location() != "#general" {
		t.Fatalf("[ opened %s, want #general", m.Location())
	}
}

func readPosition(t *testing.T, s bus.Store, actor, path string) int64 {
	t.Helper()
	positions, err := s.ReadPositions(context.Background(), actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range positions {
		if p.Channel == path {
			return p.LastReadID
		}
	}
	return 0
}

// readStore is a store where #old's only unread messages are replies in a
// thread the actor read up to its root, and #small holds two unread roots.
func readStore(t *testing.T) (bus.Store, bus.Message, []bus.Message) {
	s := tempStore(t)
	ctx := context.Background()
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hello"})
	root := post(t, s, bus.PostInput{Channel: "old", Author: "aviral/captain", Text: "an old thread"})
	post(t, s, bus.PostInput{Channel: "old", Author: "aviral/captain", Text: "a newer root"})
	if err := s.SetReadPosition(ctx, "aviral", "old", root.ID+1); err != nil {
		t.Fatal(err)
	}
	replies := []bus.Message{
		post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/trooper", Text: "late reply one"}),
		post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/judge", Text: "late reply two"}),
	}
	post(t, s, bus.PostInput{Channel: "small", Author: "aviral/judge", Text: "small one"})
	post(t, s, bus.PostInput{Channel: "small", Author: "aviral/judge", Text: "small two"})
	return s, root, replies
}

// (a) Replies are not channel unread (C01): a channel whose only unread
// messages are replies in an old thread has no badge; opening it advances
// the position past them, while the thread says how many are new until the
// thread pane draws them.
func TestUnseenRepliesKeepAnOldThreadUnread(t *testing.T) {
	t.Parallel()
	s, root, replies := readStore(t)
	m := open(t, s, "aviral", 160, 45)
	if row, _ := sideLine(m, "# old"); strings.ContainsAny(row, "0123456789") {
		t.Fatalf("old row %q: replies alone are not channel unread", row)
	}
	selectSide(t, m, "# old")
	press(m, "enter")
	if m.Location() != "#old" || m.items[m.mainCur].msg.ID != root.ID {
		t.Fatalf("at %s on %d, want #old on the thread with unseen replies %d", m.Location(), m.items[m.mainCur].msg.ID, root.ID)
	}
	if got := readPosition(t, s, "aviral", "old"); got != replies[1].ID {
		t.Fatalf("opening #old: position %d, want past the replies at %d", got, replies[1].ID)
	}
	main := mainColumn(m)
	if !strings.Contains(main, "2 replies  2 new") || strings.Contains(main, " New ") {
		t.Fatalf("the old thread is not marked as having new replies:\n%s", main)
	}
	press(m, "enter")
	if strings.Contains(mainColumn(m), "2 new") {
		t.Fatal("the new-reply count stayed after the replies were shown")
	}
	// A reply arriving in the open thread is shown, and its count clears in
	// the same frame; an unseen reply in another thread stays new.
	other := post(t, s, bus.PostInput{Channel: "old", Author: "aviral/judge", Text: "another thread"})
	post(t, s, bus.PostInput{Re: other.ID, Author: "aviral/judge", Text: "unseen elsewhere"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/trooper", Text: "live into the open thread"})
	// Deliver the re-read of the view and then of the thread by hand, with
	// nothing after them, so the frame must already be right.
	ctx := context.Background()
	items := fetchItems(ctx, s, "aviral", m.view)
	items.seq, items.refresh = m.seq+1, true
	m.Update(items)
	msgs, err := s.Read(ctx, bus.ReadFilter{Thread: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(threadMsg{seq: m.seq + 2, id: m.threadID, refresh: true, msgs: msgs})
	rows := strings.Split(mainColumn(m), "\n")
	for i, row := range rows {
		if strings.Contains(row, "an old thread") && strings.Contains(rows[i+1], "new") {
			t.Fatalf("a shown live reply still counts as new: %q", rows[i+1])
		}
	}
	if !strings.Contains(threadColumn(m), "live into the open thread") || !strings.Contains(mainColumn(m), "1 new") {
		t.Fatalf("want the live reply shown and the other thread's reply still new:\n%s", strings.Join(plain(m), "\n"))
	}
}

// (b) Hover does not mark (C01): moving the sidebar cursor previews a
// channel and marks nothing; enter, or moving focus into the main pane,
// opens it, and from then on what is drawn is read.
func TestHoverAndFittingChannels(t *testing.T) {
	t.Parallel()
	s, root, replies := readStore(t)
	m := open(t, s, "aviral", 160, 45)
	selectSide(t, m, "# general")
	press(m, "j", "j") // hover #old, then #small
	if m.Location() != "#small" || !strings.Contains(mainColumn(m), "small two") {
		t.Fatalf("hovering did not preview #small: %s", m.Location())
	}
	if got := readPosition(t, s, "aviral", "old"); got != root.ID+1 {
		t.Fatalf("hovering past #old moved its position to %d", got)
	}
	if n := channelUnread(t, s, "aviral", "small"); n != 2 {
		t.Fatalf("a hovered #small was marked: unread %d", n)
	}
	press(m, "enter") // open it: what is drawn is read
	if m.focus != PaneMain || channelUnread(t, s, "aviral", "small") != 0 {
		t.Fatalf("after enter: focus %s, #small unread %d", m.focus, channelUnread(t, s, "aviral", "small"))
	}
	// Focus moving into the main pane opens a previewed channel too.
	selectSide(t, m, "# old")
	if got := readPosition(t, s, "aviral", "old"); got != root.ID+1 {
		t.Fatalf("hovering #old moved its position to %d", got)
	}
	press(m, "ctrl+l")
	if got := readPosition(t, s, "aviral", "old"); got != replies[1].ID {
		t.Fatalf("after focusing #old: position %d, want %d", got, replies[1].ID)
	}
}

// (c) A live reply into an old thread is not seen on arrival: the thread
// says "1 new" until its replies are drawn, but it does not hold the
// channel's position (C01); a live root that is drawn is read.
func TestLiveReplyIntoAnOldThreadStaysUnread(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain", Text: "first thread"})
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain", Text: "second thread"})
	m := open(t, s, "aviral", 160, 45)
	if channelUnread(t, s, "aviral", "general") != 0 || !m.mainVP.AtBottom() {
		t.Fatal("setup: #general should be read with its bottom on screen")
	}
	reply := post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/judge", Text: "a late reply"})
	drain(m, func() tea.Msg { return liveMsg{head: reply.ID} })
	if !strings.Contains(mainColumn(m), "1 new") {
		t.Fatalf("the thread does not show its new reply:\n%s", mainColumn(m))
	}
	if row, _ := sideLine(m, "# general"); strings.ContainsAny(row, "0123456789") {
		t.Fatalf("general row %q counts a reply as channel unread", row)
	}
	newRoot := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/judge", Text: "a live root"})
	drain(m, func() tea.Msg { return liveMsg{head: newRoot.ID} })
	if got := readPosition(t, s, "aviral", "general"); got != newRoot.ID {
		t.Fatalf("a drawn live root: position %d, want %d", got, newRoot.ID)
	}
	if !strings.Contains(mainColumn(m), "1 new") {
		t.Fatal("the unseen reply stopped counting as new")
	}
	press(m, "gg", "enter") // show the reply
	if strings.Contains(mainColumn(m), "1 new") {
		t.Fatalf("the drawn reply still counts as new:\n%s", mainColumn(m))
	}
}

// Nothing is marked under the help overlay or below the minimum size.
func TestHelpAndTinyTerminalsMarkNothing(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain", Text: "one"})
	m := open(t, s, "aviral", 30, 8)
	if got := readPosition(t, s, "aviral", "general"); got != 0 {
		t.Fatalf("a too-small terminal marked #general through %d", got)
	}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	drain(m, cmd)
	if channelUnread(t, s, "aviral", "general") != 0 {
		t.Fatal("growing to 80x24 did not mark the drawn root")
	}
	press(m, "?")
	p := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain", Text: "two"})
	drain(m, func() tea.Msg { return liveMsg{head: p.ID} })
	if got := readPosition(t, s, "aviral", "general"); got == p.ID {
		t.Fatal("a root that arrived under the help overlay was marked read")
	}
	_, cmd = m.Update(keyMsgs("esc")[0])
	drain(m, cmd)
	if got := readPosition(t, s, "aviral", "general"); got != p.ID {
		t.Fatalf("closing help did not mark the drawn root: %d", got)
	}
}

// Late answers lose to newer ones.
func TestOlderAnswersAreDropped(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	loc := m.Location()
	newer := itemsMsg{seq: m.seq + 2, loc: loc, refresh: true, items: m.items[:1]}
	older := itemsMsg{seq: m.seq + 1, loc: loc, refresh: true, items: nil}
	m.Update(newer)
	m.Update(older)
	if len(m.items) != 1 {
		t.Fatalf("an older refresh replaced a newer one: %d items", len(m.items))
	}
	m.Update(sidebarMsg{seq: m.seq + 3, channels: m.channels[:1]})
	m.Update(sidebarMsg{seq: m.seq + 1, channels: nil})
	if len(m.channels) != 1 {
		t.Fatal("an older sidebar answer replaced a newer one")
	}
}

func channelUnread(t *testing.T, s bus.Store, actor, path string) int64 {
	t.Helper()
	channels, err := s.Channels(context.Background(), bus.ChannelFilter{Actor: actor})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range channels {
		if c.Path == path {
			return c.Unread
		}
	}
	t.Fatalf("no channel %s", path)
	return 0
}

// mainColumn is the main pane of a plain frame, one string per row.
func mainColumn(m *Model) string {
	sideW, mainW, _ := m.columns()
	var out []string
	for _, row := range plain(m) {
		cells := []rune(row)
		if len(cells) >= sideW+mainW {
			out = append(out, string(cells[sideW:sideW+mainW]))
		}
	}
	return strings.Join(out, "\n")
}

func threadColumn(m *Model) string {
	sideW, mainW, threadW := m.columns()
	var out []string
	for _, row := range plain(m) {
		cells := []rune(row)
		if threadW > 0 && len(cells) >= sideW+mainW+threadW {
			out = append(out, string(cells[sideW+mainW:]))
		}
	}
	return strings.Join(out, "\n")
}

func TestThreadGroupingAndThreadPane(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45)
	selectSide(t, m, "# bus-store")
	press(m, "enter")
	main := mainColumn(m)
	if !strings.Contains(plain(m)[1], "# bus-store") || !strings.Contains(plain(m)[3], "m/dotfiles/bus-store · 6 threads · 17 messages") {
		t.Fatalf("header %q / %q: want # bus-store and 6 threads", plain(m)[1], plain(m)[3])
	}
	for _, want := range []string{
		"CAP  captain-bus-store  ", "T01  trooper-bus-store-1  ",
		"S01: drafted Store", "S02 kicking off", "Judge summary for  @aviral ",
	} {
		if !strings.Contains(main, want) {
			t.Fatalf("channel pane lacks %q:\n%s", want, main)
		}
	}
	// Replies stay in their thread: the root carries their count and the
	// last reply time.
	if strings.Contains(main, "Added a test that ReplyTo") {
		t.Fatalf("a reply is listed in the channel pane:\n%s", main)
	}
	if !regexp.MustCompile(`4 replies +(\d new +)?Last reply today at \d\d:\d\d`).MatchString(main) || !regexp.MustCompile(`3 replies +(\d new +)?Last reply today at \d\d:\d\d`).MatchString(main) {
		t.Fatalf("roots lack reply counts with the last reply time:\n%s", main)
	}
	if !strings.Contains(main, "S01") || !strings.Contains(main, "S03") {
		t.Fatalf("step badges missing:\n%s", main)
	}
	// Mentions are highlighted; the acting actor's own stands out.
	me := m.mentionStyle(true).Render("@aviral")
	if !strings.Contains(m.Render(), me) {
		t.Fatal("the mention of the acting actor is not highlighted")
	}

	// enter on the S01 root opens root plus replies, quotes included.
	press(m, "gg", "jj", "enter")
	thread := threadColumn(m)
	if m.focus != PaneThread || len(m.thread) != 5 || !strings.Contains(thread, " 4 replies ─") {
		t.Fatalf("thread pane: focus %s, %d messages:\n%s", m.focus, len(m.thread), thread)
	}
	for _, want := range []string{"S01: drafted Store", "Added a test that ReplyTo", "┃ judge-bus-store-1: Threading is fine.", "◆ decision"} {
		if !strings.Contains(thread, want) {
			t.Fatalf("thread pane lacks %q:\n%s", want, thread)
		}
	}
	other := m.mentionStyle(false).Render("@judge-bus-store-1")
	if !strings.Contains(m.Render(), other) {
		t.Fatal("a mention of another actor is not highlighted in the thread")
	}

	// enter on a reply (here in the Inbox) opens its thread with it selected.
	selectSide(t, m, "Inbox")
	press(m, "enter", "3", "G")
	for m.items[m.mainCur].msg.Re == 0 && m.mainCur > 0 {
		press(m, "k")
	}
	if m.items[m.mainCur].msg.Re == 0 {
		t.Fatal("setup: the inbox holds no reply")
	}
	reply := m.items[m.mainCur].msg
	press(m, "enter")
	if len(m.thread) < 2 || m.thread[0].ID != reply.Re || m.thread[m.threadCur].ID != reply.ID {
		t.Fatalf("enter on reply %d: thread root %v, selected %v", reply.ID, m.thread[0].ID, m.thread[m.threadCur].ID)
	}
}

// runtime drives a model the way Bubble Tea does: one goroutine owns the
// model and applies messages in order; every command runs in its own
// goroutine and sends its result back. The test reads state through do.
type runtime struct {
	msgs chan tea.Msg
	ops  chan func()
	stop chan struct{}
	run  func(tea.Cmd) // runs a command off the model's goroutine
}

func startRuntime(t *testing.T, m *Model) *runtime {
	rt := &runtime{msgs: make(chan tea.Msg, 64), ops: make(chan func()), stop: make(chan struct{})}
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			switch msg := c().(type) {
			case nil, tea.QuitMsg:
			case tea.BatchMsg:
				for _, c := range msg {
					run(c)
				}
			default:
				select {
				case rt.msgs <- msg:
				case <-rt.stop:
				}
			}
		}()
	}
	rt.run = run
	go func() {
		run(m.Init())
		for {
			select {
			case msg := <-rt.msgs:
				_, cmd := m.Update(msg)
				run(cmd)
			case op := <-rt.ops:
				op()
			case <-rt.stop:
				return
			}
		}
	}()
	t.Cleanup(func() { close(rt.stop) })
	return rt
}

func (rt *runtime) do(f func()) {
	done := make(chan struct{})
	rt.ops <- func() { f(); close(done) }
	<-done
}

func (rt *runtime) send(msgs ...tea.Msg) {
	for _, msg := range msgs {
		rt.msgs <- msg
	}
}

// frame is the plain frame, read on the model's goroutine.
func (rt *runtime) frame(m *Model) string {
	var out string
	rt.do(func() { out = ansi.Strip(m.Render()) })
	return out
}

// within polls until cond holds or d passes, and reports how long it took.
func within(d time.Duration, cond func() bool) (time.Duration, bool) {
	start := time.Now()
	for time.Since(start) < d {
		if cond() {
			return time.Since(start), true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return time.Since(start), cond()
}

func TestLivePostFromAnotherProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	ctx, cancel := context.WithCancel(context.Background())
	s, err := sqlitebus.Open(ctx, path, blobstore.Dir(path+".files"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	t.Cleanup(cancel) // runs first: ends the pending Wait before the store closes
	if err := SeedDemo(ctx, s); err != nil {
		t.Fatal(err)
	}
	t.Setenv(StateEnv, filepath.Join(t.TempDir(), "holotable.json"))
	m := New(ctx, s, DemoUser)
	rt := startRuntime(t, m)
	rt.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	if _, ok := within(2*time.Second, func() bool { return strings.Contains(rt.frame(m), "5 threads ·") }); !ok {
		t.Fatalf("the holotable did not load:\n%s", rt.frame(m))
	}

	// Open #general (startup only previews it), then select the kickoff
	// thread and open it; note the selection and scroll.
	for _, k := range []string{"enter", "g", "g", "t"} {
		rt.send(keyMsgs(k)[0])
	}
	var selected, root int64
	var offset, threadCur int
	if _, ok := within(2*time.Second, func() bool {
		ok := false
		rt.do(func() { ok = len(m.thread) == 3 })
		return ok
	}); !ok {
		t.Fatal("the kickoff thread did not open")
	}
	rt.do(func() {
		selected, root, offset, threadCur = m.items[m.mainCur].msg.ID, m.threadID, m.mainVP.YOffset(), m.threadCur
	})

	posted := func(env ...string) time.Time {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), append([]string{"HOLOTABLE_TEST_POST=" + path}, env...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("second process: %v\n%s", err, out)
		}
		return time.Now()
	}

	// A new thread from another process appears without a key press.
	posted("HOLOTABLE_TEST_CHANNEL=general", "HOLOTABLE_TEST_AUTHOR=aviral/captain-holotable-comms",
		"HOLOTABLE_TEST_TEXT=Live from another process: S02 is in review.")
	took, ok := within(time.Second, func() bool {
		return strings.Contains(rt.frame(m), "Live from another process") && strings.Contains(rt.frame(m), "6 threads ·")
	})
	if !ok {
		t.Fatalf("the live post did not appear within a second:\n%s", rt.frame(m))
	}
	t.Logf("live root appeared after %v", took)

	// A reply in the open thread appears in the thread pane, and the root's
	// reply count follows.
	posted("HOLOTABLE_TEST_RE="+strconv.FormatInt(root, 10), "HOLOTABLE_TEST_AUTHOR=aviral/commander",
		"HOLOTABLE_TEST_TEXT=Live reply: on it.")
	took, ok = within(time.Second, func() bool {
		f := rt.frame(m)
		return strings.Contains(f, "Live reply: on it.") && strings.Contains(f, " 3 replies ─") && strings.Contains(f, "3 replies  today at")
	})
	if !ok {
		t.Fatalf("the live reply did not appear within a second:\n%s", rt.frame(m))
	}
	t.Logf("live reply appeared after %v", took)

	rt.do(func() {
		if got := m.items[m.mainCur].msg.ID; got != selected {
			t.Errorf("selection moved from %d to %d", selected, got)
		}
		if got := m.mainVP.YOffset(); got != offset {
			t.Errorf("scroll moved from %d to %d", offset, got)
		}
		if m.threadID != root || m.threadCur != threadCur {
			t.Errorf("thread selection moved: thread %d cursor %d, want %d cursor %d", m.threadID, m.threadCur, root, threadCur)
		}
		if err := m.Err(); err != nil {
			t.Errorf("status error: %v", err)
		}
	})
}

// Concurrent saves by many actors all land: none is lost to another's
// read-modify-write.
func TestConcurrentStateSavesMerge(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "holotable.json")
	const n = 24
	errs := make(chan error, n)
	for i := range n {
		go func() {
			errs <- saveActorState(path, fmt.Sprintf("aviral/p%d", i), actorState{Folded: []string{fmt.Sprintf("m/%d", i)}})
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		st, err := loadActorState(path, fmt.Sprintf("aviral/p%d", i))
		if err != nil || len(st.Folded) != 1 || st.Folded[0] != fmt.Sprintf("m/%d", i) {
			t.Fatalf("actor %d: %+v, %v", i, st, err)
		}
	}
	if _, err := os.Stat(path + ".lock"); !os.IsNotExist(err) {
		t.Fatal("the lock file was left behind")
	}
	// A stale lock from a crashed writer is taken over.
	if err := os.WriteFile(path+".lock", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute)
	os.Chtimes(path+".lock", old, old)
	if err := saveActorState(path, "aviral", actorState{}); err != nil {
		t.Fatalf("a stale lock blocked the save: %v", err)
	}
}

func TestStatePathPrecedence(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv(StateEnv, "")
	for _, c := range []struct{ env, xdg, want string }{
		{"", "", "/home/someone/.local/state/mission/holotable.json"},
		{"", "/xdg", "/xdg/mission/holotable.json"},
		{"/tmp/h.json", "/xdg", "/tmp/h.json"},
	} {
		t.Setenv(StateEnv, c.env)
		t.Setenv("XDG_STATE_HOME", c.xdg)
		if got, err := StatePath(); err != nil || got != c.want {
			t.Fatalf("env %q xdg %q: %q, %v; want %q", c.env, c.xdg, got, err, c.want)
		}
	}
}
