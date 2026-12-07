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
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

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
	s, err := sqlitebus.Open(ctx, path)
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
	for _, ch := range []string{"general", "m/dotfiles/alpha", "m/dotfiles/beta", "m/other"} {
		post(t, s, bus.PostInput{Channel: ch, Author: "aviral", Text: "hello " + ch})
	}
	for range 3 {
		post(t, s, bus.PostInput{Channel: "m/dotfiles/alpha", Author: "aviral/captain", Text: "news"})
	}
	m := open(t, s, "aviral", 120, 40)

	selectSide(t, m, "m/")
	if m.Location() != "#general" {
		t.Fatalf("selecting a group opened %s", m.Location())
	}
	press(m, "enter")
	if _, ok := sideLine(m, "# alpha"); ok {
		t.Fatalf("enter did not fold m/:\n%s", strings.Join(sidebarRows(m), "\n"))
	}
	if row, _ := sideLine(m, "m/"); !strings.Contains(row, "▸ m/") || !strings.HasSuffix(row, " 3") {
		t.Fatalf("folded m/ row %q: want ▸ and the 3 unread it hides", row)
	}
	press(m, "z", "a")
	if row, ok := sideLine(m, "# alpha"); !ok || !strings.HasSuffix(row, " 3") {
		t.Fatalf("za did not unfold m/:\n%s", strings.Join(sidebarRows(m), "\n"))
	}
	press(m, "j")
	if m.side[m.sideCur].label != "dotfiles/" {
		t.Fatalf("cursor on %q, want dotfiles/", m.side[m.sideCur].label)
	}
	press(m, "za")
	if _, ok := sideLine(m, "# beta"); ok {
		t.Fatal("za did not fold m/dotfiles")
	}
	if _, ok := sideLine(m, "# other"); !ok {
		t.Fatal("folding m/dotfiles hid its sibling")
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
	if row, ok := sideLine(again, "dotfiles/"); !ok || !strings.Contains(row, "▸") {
		t.Fatalf("fold state not restored:\n%s", strings.Join(sidebarRows(again), "\n"))
	}
	other := open(t, s, "aviral/captain", 120, 40)
	if _, ok := sideLine(other, "# beta"); !ok {
		t.Fatal("another actor inherited the fold")
	}

	// za on a leaf folds the group around it and moves the cursor there.
	selectSide(t, other, "# beta")
	press(other, "za")
	if _, ok := sideLine(other, "# beta"); ok || other.side[other.sideCur].label != "dotfiles/" {
		t.Fatalf("za on a leaf: cursor on %q:\n%s", other.side[other.sideCur].label, strings.Join(sidebarRows(other), "\n"))
	}
	data, _ = os.ReadFile(statePath)
	if !strings.Contains(string(data), `"aviral/captain"`) || !strings.Contains(string(data), `"aviral"`) {
		t.Fatalf("one actor's save dropped the other's:\n%s", data)
	}
}

func TestUnreadCountsAndReadingToTheBottom(t *testing.T) {
	s := tempStore(t)
	ctx := context.Background()
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "mine, so not unread"})
	var last bus.Message
	for i := range 12 {
		last = post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain", Text: fmt.Sprintf("ops update %d", i+1)})
	}
	root := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain", Text: "question for the room"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/trooper", Text: "answer one"})
	last = post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/judge", Text: "answer two"})
	post(t, s, bus.PostInput{Channel: "zeta", Author: "aviral/judge", Text: "over here"})

	m := open(t, s, "aviral", 80, 24)
	if m.Location() != "#general" {
		t.Fatalf("opened %s", m.Location())
	}
	if row, _ := sideLine(m, "# ops"); !strings.HasSuffix(row, " 15") {
		t.Fatalf("ops row %q: want 15 unread", row)
	}
	if row, _ := sideLine(m, "# general"); strings.ContainsAny(row, "0123456789") {
		t.Fatalf("general row %q shows unread for the actor's own post", row)
	}

	press(m, "]")
	if m.Location() != "#ops" {
		t.Fatalf("] opened %s, want #ops", m.Location())
	}
	// The cursor starts on the first unread thread; the bottom is not on
	// screen, so nothing is marked yet.
	frame := strings.Join(assertFrame(t, m, 80, 24), "\n")
	if m.mainCur != 0 || !strings.Contains(frame, "●") {
		t.Fatalf("ops opened at row %d without unread dots:\n%s", m.mainCur, frame)
	}
	if row, _ := sideLine(m, "# ops"); !strings.HasSuffix(row, " 15") {
		t.Fatalf("opening ops marked it read: %q", row)
	}
	if channelUnread(t, s, "aviral", "ops") != 15 {
		t.Fatal("the store's unread changed before reading to the bottom")
	}
	press(m, "jjj")
	if channelUnread(t, s, "aviral", "ops") != 15 {
		t.Fatal("scrolling part way marked the channel read")
	}

	press(m, "G")
	if row, _ := sideLine(m, "# ops"); strings.ContainsAny(strings.TrimPrefix(row, "▌"), "0123456789") {
		t.Fatalf("ops row %q still counts unread after reading to the bottom", row)
	}
	if n := channelUnread(t, s, "aviral", "ops"); n != 0 {
		t.Fatalf("store unread after the bottom: %d", n)
	}
	positions, _ := s.ReadPositions(ctx, "aviral")
	through := int64(0)
	for _, p := range positions {
		if p.Channel == "ops" {
			through = p.LastReadID
		}
	}
	if through != last.ID {
		t.Fatalf("read positions %+v, want ops through %d (the newest reply)", positions, last.ID)
	}

	// [ and ] walk the channels with unread, wrapping, and skip read ones.
	press(m, "]")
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
	m := seeded(t, 160, 45)
	selectSide(t, m, "# bus-store")
	press(m, "enter")
	main := mainColumn(m)
	if !strings.Contains(plain(m)[0], "#m/dotfiles/bus-store · 6 threads") {
		t.Fatalf("title %q: want 6 threads", plain(m)[0])
	}
	for _, want := range []string{
		"captain-bus-store via aviral", "trooper-bus-store-1 via aviral",
		"S01: drafted Store", "S02 kicking off", "Judge summary for @aviral",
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
	if !regexp.MustCompile(`↳ 4 · \d\d:\d\d`).MatchString(main) || !regexp.MustCompile(`↳ 3 · \d\d:\d\d`).MatchString(main) {
		t.Fatalf("roots lack reply counts with the last reply time:\n%s", main)
	}
	if !strings.Contains(main, "S01") || !strings.Contains(main, "S03") {
		t.Fatalf("step badges missing:\n%s", main)
	}
	// Mentions are highlighted; the acting actor's own stands out.
	me := lg.NewStyle().Background(m.pal.insert).Foreground(m.pal.pillText).Bold(true).Render("@aviral")
	if !strings.Contains(m.Render(), me) {
		t.Fatal("the mention of the acting actor is not highlighted")
	}

	// enter on the S01 root opens root plus replies, quotes included.
	press(m, "gg", "jj", "enter")
	thread := threadColumn(m)
	if m.focus != PaneThread || len(m.thread) != 5 || !strings.Contains(thread, "Thread · 4 replies") {
		t.Fatalf("thread pane: focus %s, %d messages:\n%s", m.focus, len(m.thread), thread)
	}
	for _, want := range []string{"S01: drafted Store", "Added a test that ReplyTo", "┃ ↪ judge-bus-store-1: Threading is fine.", "◆ decision"} {
		if !strings.Contains(thread, want) {
			t.Fatalf("thread pane lacks %q:\n%s", want, thread)
		}
	}
	other := m.pal.fg(m.pal.accent).Bold(true).Render("@judge-bus-store-1")
	if !strings.Contains(m.Render(), other) {
		t.Fatal("a mention of another actor is not highlighted in the thread")
	}

	// enter on a reply (here in Activity) opens its thread with it selected.
	selectSide(t, m, "Activity")
	press(m, "enter", "G")
	for m.items[m.mainCur].msg.Re == 0 {
		press(m, "k")
	}
	reply := m.items[m.mainCur].msg
	press(m, "enter")
	if len(m.thread) < 2 || m.thread[0].ID != reply.Re || m.thread[m.threadCur].ID != reply.ID {
		t.Fatalf("enter on reply %d: thread root %v, selected %v", reply.ID, m.thread[0].ID, m.thread[m.threadCur].ID)
	}
	if !strings.Contains(threadColumn(m), "┃ ↪ captain-holotable-comms: It must fit") {
		t.Fatalf("the quoted reply's quote line is missing:\n%s", threadColumn(m))
	}
}

// runtime drives a model the way Bubble Tea does: one goroutine owns the
// model and applies messages in order; every command runs in its own
// goroutine and sends its result back. The test reads state through do.
type runtime struct {
	msgs chan tea.Msg
	ops  chan func()
	stop chan struct{}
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
	s, err := sqlitebus.Open(ctx, path)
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
	if _, ok := within(2*time.Second, func() bool { return strings.Contains(rt.frame(m), "#general · 4 threads") }); !ok {
		t.Fatalf("the holotable did not load:\n%s", rt.frame(m))
	}

	// Select the kickoff thread and open it; note the selection and scroll.
	for _, k := range []string{"g", "g", "t"} {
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
		return strings.Contains(rt.frame(m), "Live from another process") && strings.Contains(rt.frame(m), "#general · 5 threads")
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
		return strings.Contains(f, "Live reply: on it.") && strings.Contains(f, "Thread · 3 replies") && strings.Contains(f, "↳ 3 ·")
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
