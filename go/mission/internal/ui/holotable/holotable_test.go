package holotable

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

func tempStore(t testing.TB) bus.Store {
	t.Helper()
	s, err := sqlitebus.Open(context.Background(), filepath.Join(t.TempDir(), "bus.db"), blobstore.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// open builds a model on s at w x h and delivers its initial loads. The live
// follow is off, since the port's Wait blocks; TestLivePost runs it. The fold
// state goes to a per-test file unless the test chose one.
func open(t testing.TB, s bus.Store, actor string, w, h int, opts ...Option) *Model {
	t.Helper()
	m := openIdle(t, s, actor, w, h, opts...)
	if !m.drawer() {
		press(m, "enter") // the actor opens the start view, which engages it
	}
	return m
}

// openIdle starts the model as the binary does, with no key pressed: the
// start view shows with focus in the sidebar, marking nothing.
func openIdle(t testing.TB, s bus.Store, actor string, w, h int, opts ...Option) *Model {
	t.Helper()
	m := New(context.Background(), s, actor, opts...)
	if os.Getenv(StateEnv) == "" {
		m.statePath, m.errs[srcState] = filepath.Join(t.TempDir(), "holotable.json"), nil
	}
	m.live = false
	// The countdown's tick would sleep a second in drain and then schedule
	// the next; tests deliver taskTickMsg themselves.
	m.tick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil }
	m.motion.still() // anim_test runs the frames itself
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	drain(m, m.Init())
	if err := m.Err(); err != nil {
		t.Fatal(err)
	}
	return m
}

// seeded opens a temp store seeded with the demo, as the demo human.
func seeded(t *testing.T, w, h int, opts ...Option) *Model {
	t.Helper()
	s := tempStore(t)
	if err := SeedDemo(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	return open(t, s, DemoUser, w, h, opts...)
}

// drain runs commands the way the Bubble Tea runtime would, feeding store
// results back into the model. It reports whether a command asked to quit.
func drain(m *Model, cmd tea.Cmd) bool {
	quit := false
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case tea.QuitMsg:
			quit = true
		default:
			_, next := m.Update(msg)
			queue = append(queue, next)
		}
	}
	return quit
}

// press sends a key script and delivers the resulting loads. Words are named
// keys ("tab", "ctrl+h", "enter"); a word of plain letters, such as "gg" or
// "kk", is typed one key at a time. It reports whether any key quit.
func press(m *Model, script ...string) bool {
	quit := false
	for _, k := range script {
		for _, msg := range keyMsgs(k) {
			_, cmd := m.Update(msg)
			quit = drain(m, cmd) || quit
		}
	}
	return quit
}

func keyMsgs(k string) []tea.KeyPressMsg {
	named := map[string]tea.KeyPressMsg{
		"tab":         {Code: tea.KeyTab},
		"shift+tab":   {Code: tea.KeyTab, Mod: tea.ModShift},
		"enter":       {Code: tea.KeyEnter},
		"shift+enter": {Code: tea.KeyEnter, Mod: tea.ModShift},
		"alt+enter":   {Code: tea.KeyEnter, Mod: tea.ModAlt},
		"esc":         {Code: tea.KeyEscape},
		"down":        {Code: tea.KeyDown},
		"backspace":   {Code: tea.KeyBackspace},
		"up":          {Code: tea.KeyUp},
		"space":       {Code: ' ', Text: " "},
	}
	if msg, ok := named[k]; ok {
		return []tea.KeyPressMsg{msg}
	}
	if r, ok := strings.CutPrefix(k, "ctrl+"); ok {
		return []tea.KeyPressMsg{{Code: rune(r[0]), Mod: tea.ModCtrl}}
	}
	var msgs []tea.KeyPressMsg
	for _, r := range k {
		msgs = append(msgs, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return msgs
}

func plain(m *Model) []string { return strings.Split(pillCaps.Replace(ansi.Strip(m.Render())), "\n") }

// pillCaps reads the pills' round caps and the tags' half-block ends as the
// cells they occupy, so text checks see " 13 " as they did when the pills
// were square.
var pillCaps = strings.NewReplacer(pillCapLeft, " ", pillCapRight, " ", tagEndLeft, " ", tagEndRight, " ")

// statusRow stands in for the status bar the frame no longer has: the
// mode, the location and the focused pane from the model, then the header
// boxes' bottom-edge row as drawn, which carries any notice.
func statusRow(m *Model) string {
	rows := plain(m)
	return fmt.Sprintf("%s %s  ·  %s  as %s  ? help | %s", m.mode, m.Location(), m.focus, m.actor, rows[min(len(rows)-1, m.headH()-1)])
}

// assertFrame checks the frame is exactly w by h with no row wider than w.
func assertFrame(t *testing.T, m *Model, w, h int) []string {
	t.Helper()
	out := m.Render()
	rows := strings.Split(out, "\n")
	if len(rows) != h {
		t.Fatalf("%dx%d: frame has %d rows", w, h, len(rows))
	}
	for i, row := range rows {
		if got := lg.Width(row); got != w {
			t.Fatalf("%dx%d: row %d is %d columns: %q", w, h, i+1, got, ansi.Strip(row))
		}
	}
	return strings.Split(ansi.Strip(out), "\n")
}

// sidebarRows is the sidebar column of a plain frame inside its border,
// less its one-column left margin and trailing blanks: the top and bottom
// edges are left out, so row 0 is the workspace title.
func sidebarRows(m *Model) []string {
	sideW, _, _ := m.columns()
	var out []string
	for _, row := range plain(m)[1 : m.height-1] {
		cells := []rune(row)
		out = append(out, strings.TrimRight(string(cells[2:sideW-1]), " ")) // less the border
	}
	return out
}

func TestSeedDemoThroughThePort(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	ctx := context.Background()
	msgs, err := m.store.Read(ctx, bus.ReadFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) < 38 || len(msgs) > 50 {
		t.Fatalf("seeded %d messages, want about 40", len(msgs))
	}
	// The cast is checked from the store, not from DemoActors.
	actors, _ := m.store.Actors(ctx)
	roles := map[string]int{}
	role := regexp.MustCompile(`^aviral/(commander|captain|trooper|judge)\b`)
	humans := 0
	for _, a := range actors {
		if a.ID == DemoUser {
			humans++
		}
		if r := role.FindStringSubmatch(a.ID); r != nil {
			roles[r[1]]++
		}
	}
	if humans != 1 || roles["commander"] != 1 || roles["captain"] != 2 || roles["trooper"] < 3 || roles["judge"] < 1 {
		t.Fatalf("cast is %d human, %v; want 1 human, 1 commander, 2 captains, >=3 troopers, a judge", humans, roles)
	}
	channels, _ := m.store.Channels(ctx, bus.ChannelFilter{})
	if len(channels) != len(DemoChannels) {
		t.Fatalf("seeded %d channels, want %d", len(channels), len(DemoChannels))
	}
	decisions, _ := m.store.Read(ctx, bus.ReadFilter{Labels: map[string]string{"kind": "decision"}})
	steps, _ := m.store.Read(ctx, bus.ReadFilter{LabelKeys: []string{"step"}})
	mentioned := 0
	replies := map[int64]int{}
	for _, msg := range msgs {
		if len(msg.Mentions) > 0 {
			mentioned++
		}
		if msg.Re != 0 {
			replies[msg.Re]++
		}
	}
	if len(decisions) < 3 || len(steps) < 10 || mentioned < 5 {
		t.Fatalf("labels and mentions too thin: %d decisions, %d step labels, %d mentions", len(decisions), len(steps), mentioned)
	}
	inRange := 0
	for _, n := range replies {
		if n >= 2 && n <= 5 {
			inRange++
		}
	}
	if inRange < 5 {
		t.Fatalf("only %d threads with 2-5 replies", inRange)
	}
}

// The frame has no status bar: the sidebar's bordered box, the main
// pane's header box, its list and its composer fill every row; "? help"
// sits in the sidebar's bottom edge, and no mode is named anywhere.
func TestLayoutRegionsWithoutAStatusBar(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	rows := assertFrame(t, m, 120, 40)
	for _, want := range []string{"holotable", "# general"} {
		if !strings.Contains(rows[1], want) {
			t.Fatalf("title row %q lacks %q", rows[1], want)
		}
	}
	if !strings.Contains(pillCaps.Replace(rows[2]), "  AVI  aviral") || !strings.Contains(rows[3], "5 threads · 9 messages") {
		t.Fatalf("rows %q / %q: want the actor and the channel's counts", rows[2], rows[3])
	}
	frame := strings.Join(rows, "\n")
	for _, want := range []string{"@ Inbox", "◉ Tasks", "▾ Channels", "# general", "# commander", "▾ dotfiles", "# bus-store", "# holotable-comms"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("sidebar lacks %q:\n%s", want, frame)
		}
	}
	if !strings.Contains(frame, "Weekly: two missions active") {
		t.Fatalf("main pane lacks the newest #general thread:\n%s", frame)
	}
	if composer := rows[len(rows)-2]; !strings.Contains(composer, "│ Message #general") {
		t.Fatalf("composer row missing above the bottom border: %q", composer)
	}
	last := rows[len(rows)-1]
	if !strings.Contains(last, " ? help ─╯") || !strings.Contains(last, "╰──") {
		t.Fatalf("the last row is not the sidebar's and the composer's bottom edges: %q", last)
	}
	for _, mode := range []string{"NORMAL", "INSERT", "FILTER", "as aviral"} {
		for _, keys := range [][]string{nil, {"i"}} {
			press(m, keys...)
			if strings.Contains(strings.Join(plain(m), "\n"), mode) {
				t.Fatalf("the frame names %q after %v", mode, keys)
			}
			press(m, "esc")
		}
	}
	if strings.Contains(frame, "q close") {
		t.Fatal("thread pane is open before it is toggled")
	}
}

func TestInsertModeUsesTheComposer(t *testing.T) {
	t.Parallel()
	m := seeded(t, 100, 30)
	press(m, "i")
	if m.mode != ModeInsert || !strings.Contains(statusRow(m), "INSERT") || !m.composer.Focused() {
		t.Fatalf("i did not enter insert mode: %q", statusRow(m))
	}
	if press(m, "qjk") || m.mode != ModeInsert {
		t.Fatal("a key left insert mode")
	}
	if got := m.composer.Value(); got != "qjk" {
		t.Fatalf("composer holds %q, want the typed text", got)
	}
	if !strings.Contains(plain(m)[m.height-2], "│ qjk") {
		t.Fatal("composer text is not drawn")
	}
	press(m, "esc")
	if m.mode != ModeNormal || !strings.Contains(statusRow(m), "NORMAL") || m.composer.Focused() {
		t.Fatal("esc did not return to normal mode")
	}
}

func TestCtrlCQuitsFromAnywhere(t *testing.T) {
	t.Parallel()
	m := seeded(t, 100, 30)
	if !press(m, "ctrl+c") {
		t.Fatal("ctrl+c did not quit in normal mode")
	}
	press(m, "?")
	if !m.help || !press(m, "ctrl+c") {
		t.Fatal("ctrl+c did not quit under the help overlay")
	}
	press(m, "esc", "i")
	if m.mode != ModeInsert || !press(m, "ctrl+c") {
		t.Fatal("ctrl+c did not quit in insert mode")
	}
}

func TestQClosesHelpBeforeQuitting(t *testing.T) {
	t.Parallel()
	m := seeded(t, 100, 30)
	press(m, "?")
	if press(m, "q") || m.help {
		t.Fatal("q under help did not just close the help")
	}
	if !press(m, "q") {
		t.Fatal("the second q did not quit")
	}
}

func TestThreadPaneToggle(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	press(m, "t")
	frame := strings.Join(assertFrame(t, m, 120, 40), "\n")
	if !m.threadOpen || !strings.Contains(frame, "Thread") {
		t.Fatalf("t did not open the thread pane:\n%s", frame)
	}
	press(m, "k") // the labels reminder, with two replies
	frame = strings.Join(plain(m), "\n")
	if !strings.Contains(frame, " 2 replies ─") || !strings.Contains(frame, "Same for holotable.") {
		t.Fatalf("thread pane does not follow the selection:\n%s", frame)
	}
	press(m, "t")
	if m.threadOpen || strings.Contains(strings.Join(plain(m), "\n"), "q close") {
		t.Fatal("t did not close the thread pane")
	}
	press(m, "enter")
	if !m.threadOpen || m.focus != PaneThread {
		t.Fatal("enter on a message did not open and focus its thread")
	}
	if press(m, "q") || m.threadOpen || m.focus != PaneMain {
		t.Fatal("q did not step back from the thread pane")
	}
	if !press(m, "q") {
		t.Fatal("q with nothing open did not quit")
	}
}

func TestThreadLabelsAreNotTruncated(t *testing.T) {
	t.Parallel()
	m := seeded(t, 80, 24)
	// #m/dotfiles/bus-store, S01 thread: its last reply is a decision.
	press(m, "ctrl+h")
	selectSide(t, m, "# bus-store")
	press(m, "enter", "gg", "jj", "enter", "G")
	frame := strings.Join(assertFrame(t, m, 80, 24), "\n")
	// Too narrow for both on one line, the step tag wraps whole under the
	// decision tag rather than being cut.
	if pane := threadColumn(m); !regexp.MustCompile(`◆ decision \s*\n│\s+S01 `).MatchString(pane) {
		t.Fatalf("decision label is not whole in the thread pane:\n%s", pane)
	}
	if strings.Contains(frame, "◆ de…") {
		t.Fatal("decision label truncated")
	}
}

func TestFocusMovement(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	steps := []struct {
		key  string
		want Pane
	}{
		{"tab", PaneSidebar}, // main -> sidebar wraps with two panes
		{"tab", PaneMain},
		{"shift+tab", PaneSidebar},
		{"ctrl+l", PaneMain},
		{"t", PaneMain},
		{"ctrl+l", PaneThread},
		{"tab", PaneSidebar},
		{"ctrl+h", PaneThread},
		{"shift+tab", PaneMain},
		{"ctrl+h", PaneSidebar},
	}
	for i, s := range steps {
		press(m, s.key)
		if m.focus != s.want {
			t.Fatalf("step %d (%s): focus %s, want %s", i+1, s.key, m.focus, s.want)
		}
		if !strings.Contains(statusRow(m), s.want.String()) {
			t.Fatalf("step %d: status bar %q does not name the focus", i+1, statusRow(m))
		}
	}
}

func TestMovementWithinPanes(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	// The human read #general through the labels thread: the cursor starts
	// on the first thread after it.
	if m.mainCur != 2 || !strings.HasPrefix(m.items[m.mainCur].msg.Text, "The holotable shell is up") {
		t.Fatalf("main cursor starts on %d, not the first unread thread", m.mainCur)
	}
	press(m, "gg")
	if m.mainCur != 0 {
		t.Fatalf("gg: cursor %d", m.mainCur)
	}
	press(m, "j")
	if m.mainCur != 1 {
		t.Fatalf("j: cursor %d", m.mainCur)
	}
	press(m, "G")
	if m.mainCur != len(m.items)-1 {
		t.Fatalf("G: cursor %d", m.mainCur)
	}
	press(m, "ctrl+u")
	if m.mainCur != max(0, len(m.items)-1-m.halfPage()) {
		t.Fatalf("ctrl+u: cursor %d", m.mainCur)
	}
	press(m, "ctrl+d")
	if m.mainCur != len(m.items)-1 {
		t.Fatalf("ctrl+d: cursor %d", m.mainCur)
	}

	// In the sidebar, moving selects and opens a view, skipping headings.
	press(m, "ctrl+h", "gg")
	if m.Location() != "inbox" {
		t.Fatalf("gg in the sidebar opened %s", m.Location())
	}
	press(m, "j")
	if m.Location() != "tags" {
		t.Fatalf("j in the sidebar opened %s", m.Location())
	}
	press(m, "j")
	if m.Location() != "tasks · open" {
		t.Fatalf("j in the sidebar opened %s", m.Location())
	}
	press(m, "j")
	if m.Location() != "tasks · open" || m.side[m.sideCur].label != "Channels" {
		t.Fatalf("j onto the Channels section header opened %s", m.Location())
	}
	press(m, "j")
	if m.Location() != "#commander" {
		t.Fatalf("j past the Channels header opened %s", m.Location())
	}
	press(m, "G")
	if m.sideCur != len(m.side)-1 || m.view.kind != entryFollowThread {
		t.Fatalf("G in the sidebar did not reach the last followed thread: %s", m.Location())
	}
	selectSide(t, m, "# holotable-comms")
	press(m, "enter", "gg", "j", "enter") // the frame sketch: four replies
	if m.focus != PaneThread || len(m.thread) != 5 {
		t.Fatalf("opening the frame-sketch thread: focus %s, %d messages", m.focus, len(m.thread))
	}
	press(m, "G")
	if m.threadCur != 4 {
		t.Fatalf("G in the thread pane: cursor %d", m.threadCur)
	}
}

// TestStoreCallsAreCommands checks that keys never read the store inline: a
// move returns a command, and the view changes only when its result arrives.
func TestStoreCallsAreCommands(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	m.Update(keyMsgs("ctrl+h")[0])
	_, cmd := m.Update(keyMsgs("k")[0]) // #commander
	if cmd == nil || !m.loading || len(m.items) != 0 {
		t.Fatal("moving in the sidebar did not defer the read to a command")
	}
	if !strings.Contains(strings.Join(plain(m), "\n"), "Loading…") {
		t.Fatal("a pending view does not say it is loading")
	}
	drain(m, cmd)
	if m.loading || len(m.items) == 0 {
		t.Fatal("the read result was not applied")
	}
	// A stale answer for a view the user has left is dropped.
	m.Update(itemsMsg{loc: "#elsewhere", items: nil})
	if len(m.items) == 0 {
		t.Fatal("a stale result replaced the open view")
	}
}

func TestHelpOverlayListsEveryBinding(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{120, 40}, {100, 24}} {
		m := seeded(t, size[0], size[1])
		frame := helpSeen(t, m)
		for _, b := range Keymap {
			if !strings.Contains(frame, b.Help().Key) || !strings.Contains(frame, b.Help().Desc) {
				t.Fatalf("%dx%d: help lacks %q %q:\n%s", size[0], size[1], b.Help().Key, b.Help().Desc, frame)
			}
		}
		for _, g := range keyGroups() {
			if !strings.Contains(frame, g) {
				t.Fatalf("help lacks group %s", g)
			}
		}
		if !strings.Contains(frame, "? · q · esc  close this help") {
			t.Fatalf("help footer is not built from the closing bindings:\n%s", frame)
		}
		press(m, "j", "tab") // swallowed while help is open
		if m.focus != PaneMain || !m.help {
			t.Fatal("keys acted behind the help overlay")
		}
		press(m, "?")
		if m.help || strings.Contains(strings.Join(plain(m), "\n"), "close this help") {
			t.Fatal("? did not close the help overlay")
		}
		press(m, "?", "esc")
		if m.help {
			t.Fatal("esc did not close the help overlay")
		}
	}
}

func TestEveryBindingIsReachable(t *testing.T) {
	t.Parallel()
	for _, b := range Keymap {
		for _, k := range b.Keys() {
			pending := ""
			var act action
			for _, word := range strings.Fields(k) {
				for _, msg := range keyMsgs(word) {
					act, pending = resolve(pending, msg)
				}
			}
			if act != b.action {
				t.Fatalf("key %q resolves to %d, want %d (%s)", k, act, b.action, b.Help().Desc)
			}
		}
	}
}

func TestSidebarSections(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ctx := context.Background()
	paths := []string{"m/dotfiles/gamma", "a/b/c/d/e", "m/dotfiles/beta/s01", "general", "m/dotfiles/alpha", "m/zeta/one", "m/dotfiles"}
	for _, p := range paths {
		if err := s.CreateChannel(ctx, p, false, "aviral"); err != nil {
			t.Fatal(err)
		}
	}
	m := open(t, s, "aviral", 120, 40)
	got := strings.Join(sidebarRows(m), "\n")
	want := strings.Join([]string{
		"holotable",
		" AVI  aviral",
		"",
		strings.Repeat("─", 27),
		" @ Inbox",
		" ↳ Tags",
		" ◉ Tasks",
		"",
		"▾ Channels",
		"  # a/b/c/d/e",
		"  # general",
		"",
		"▾ dotfiles",
		"  # alpha",
		"  # beta/s01",
		"  # dotfiles",
		"  # gamma",
		"",
		"▾ zeta",
		"  # one",
	}, "\n")
	if !strings.HasPrefix(got, want) {
		t.Fatalf("sidebar:\n%s\nwant:\n%s", got, want)
	}
	// No path node: neither m/ nor dotfiles/ is a row.
	for _, r := range m.side {
		if strings.HasSuffix(r.label, "/") || r.label == "m" {
			t.Fatalf("a path node %q is in the sidebar", r.label)
		}
	}
	secs := buildSections([]bus.Channel{{Path: "m/dotfiles/alpha"}, {Path: "m/dotfiles/beta/s01/x"}, {Path: "ops"}, {Path: "m/aa/z"}}, ProjectBook{})
	var names []string
	for _, sec := range secs {
		var chs []string
		for _, c := range sec.Channels {
			chs = append(chs, c.Name)
		}
		names = append(names, sec.Key+"="+sec.Name+":"+strings.Join(chs, ","))
	}
	if g := strings.Join(names, " "); g != "#channels=Channels:ops m/aa=aa:z m/dotfiles=dotfiles:alpha,beta/s01/x" {
		t.Fatalf("sections: %s", g)
	}
}

func TestUnreadCountsSurviveLongNamesAt80x24(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ctx := context.Background()
	long := "m/dotfiles/a-very-long-channel-name-for-the-sidebar"
	for i := 0; i < 12; i++ {
		// Alternating authors make one group each, so not all fit on screen.
		author := []string{"aviral/captain", "aviral/trooper"}[i%2]
		if _, err := s.Post(ctx, bus.PostInput{Channel: long, Author: author, Text: "hello"}); err != nil {
			t.Fatal(err)
		}
	}
	m := open(t, s, "aviral", 100, 24)
	assertFrame(t, m, 100, 24)
	found := false
	for _, row := range sidebarRows(m) {
		if strings.Contains(row, "# a-v") {
			found = true
			// Only the rows on screen count as seen, so some stay unread.
			if !regexp.MustCompile(`… +\d+$`).MatchString(row) {
				t.Fatalf("long channel row %q: want the name truncated and the count whole", row)
			}
		}
	}
	if !found {
		t.Fatal("long channel not in the sidebar")
	}
}

// A long channel path is cut in the header box; the counts stay whole.
func TestHeaderTruncatesTheLocationOnly(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ctx := context.Background()
	long := "m/dotfiles/" + strings.Repeat("deep-", 8) + "channel"
	if _, err := s.Post(ctx, bus.PostInput{Channel: long, Author: "aviral/captain-holotable-comms", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	m := open(t, s, "aviral/captain-holotable-comms", 100, 24)
	selectSide(t, m, "# "+channelName(long)) // with no #general, startup opens the inbox
	press(m, "enter")
	rows := assertFrame(t, m, 100, 24)
	sideW, mainW, _ := m.columns()
	sub := string([]rune(rows[3])[sideW : sideW+mainW])
	if !strings.Contains(sub, "m/dotfiles/deep") || !strings.Contains(sub, "…") || !strings.HasSuffix(strings.TrimRight(sub, " │"), "1 thread · 1 message") {
		t.Fatalf("header %q: want the path cut and the counts whole", sub)
	}
	if !strings.HasSuffix(sub, "│") {
		t.Fatalf("the header box's right edge was cut: %q", sub)
	}
}

func TestResizeTo100x24(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 50)
	press(m, "t")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	for _, script := range [][]string{nil, {"t"}, {"ctrl+h"}, {"G"}, {"t", "enter"}, {"i"}} {
		press(m, script...)
		rows := assertFrame(t, m, 100, 24)
		if !strings.HasPrefix(rows[1], "│ holotable") || !strings.HasPrefix(rows[0], "╭") || !strings.Contains(rows[23], "╰") || !strings.Contains(rows[21], "╭") {
			t.Fatalf("100x24 %v: frame borders broken:\n%s", script, strings.Join(rows, "\n"))
		}
		if !strings.Contains(rows[23], " ? help ─╯") {
			t.Fatalf("100x24 %v: ? help clipped: %q", script, rows[23])
		}
	}
	// A terminal below the floor gets a message, still inside the frame.
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 8})
	assertFrame(t, m, 30, 8)
}

// TestPrintFrames writes the frames to the test log for a human to look at:
// HOLOTABLE_PRINT=1 go test -run PrintFrames -v.
func TestPrintFrames(t *testing.T) {
	t.Parallel()
	if os.Getenv("HOLOTABLE_PRINT") == "" {
		t.Skip("set HOLOTABLE_PRINT=1 to print frames")
	}
	m := seeded(t, 100, 24)
	t.Log("\n" + strings.Join(plain(m), "\n"))
	press(m, "ctrl+h", "G", "k", "enter", "gg", "jj", "enter", "G")
	t.Log("\n" + strings.Join(plain(m), "\n"))
	press(m, "?")
	t.Log("\n" + strings.Join(plain(m), "\n"))
}

// helpSeen opens help, scrolls it to the end with j, and returns every plain
// frame line seen on the way, checking each frame's size.
func helpSeen(t *testing.T, m *Model) string {
	t.Helper()
	press(m, "?")
	var seen []string
	body, _ := m.helpBody()
	for range len(body) {
		seen = append(seen, assertFrame(t, m, m.width, m.height)...)
		press(m, "j")
	}
	return strings.Join(seen, "\n")
}

func TestHelpScrollsOnShortTerminals(t *testing.T) {
	t.Parallel()
	m := seeded(t, 80, 16)
	press(m, "?")
	first := strings.Join(assertFrame(t, m, 80, 16), "\n")
	if !strings.Contains(first, "j/k scroll") || !strings.Contains(first, "close this help") {
		t.Fatalf("a short help does not say it scrolls, or lost its footer:\n%s", first)
	}
	press(m, "esc")
	cur := m.mainCur
	seen := helpSeen(t, m)
	for _, b := range Keymap {
		if !strings.Contains(seen, b.Help().Key) || !strings.Contains(seen, b.Help().Desc) {
			t.Fatalf("80x16: scrolling never shows %q %q", b.Help().Key, b.Help().Desc)
		}
	}
	if !strings.Contains(strings.Join(plain(m), "\n"), "close this help") {
		t.Fatal("the footer scrolled away")
	}
	press(m, "gg")
	if m.helpOff != 0 {
		t.Fatalf("gg in help: offset %d", m.helpOff)
	}
	if m.focus != PaneMain || m.mainCur != cur {
		t.Fatal("help scrolling moved the panes behind it")
	}
}

// TestAnswersClearOnlyTheirOwnError checks that a good thread load does not
// hide an earlier failed channel read.
func TestAnswersClearOnlyTheirOwnError(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	press(m, "t")
	m.Update(itemsMsg{seq: 1 << 30, loc: m.Location(), err: errors.New("disk on fire")})
	if !strings.Contains(statusRow(m), "disk on fire") {
		t.Fatalf("status %q lacks the items error", statusRow(m))
	}
	m.Update(threadMsg{seq: 1 << 30, id: m.threadID, msgs: m.thread})
	if !strings.Contains(statusRow(m), "disk on fire") {
		t.Fatalf("a good thread load cleared the items error: %q", statusRow(m))
	}
	m.Update(itemsMsg{seq: 1<<30 + 1, loc: m.Location(), items: []item{{msg: bus.Message{ID: 1, Author: "aviral", Text: "ok"}}}})
	if strings.Contains(statusRow(m), "error") {
		t.Fatalf("a good items load did not clear its own error: %q", statusRow(m))
	}
}

// TestHeadersKeepTimeAndRepliesAt80 opens the thread pane at 80 columns:
// the main pane's headers keep the time whole and shorten the author
// instead, and the thread summaries keep their reply count whole.
func TestHeadersKeepTimeAndRepliesAt80(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "m/dotfiles/holotable-comms", Author: "aviral/reviewer-with-a-long-profile-name", Text: "early review"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/reviewer-with-a-long-profile-name", Text: "and a follow-up"})
	if err := SeedDemo(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	m := open(t, s, DemoUser, 100, 24)
	press(m, "ctrl+h")
	selectSide(t, m, "# holotable-comms")
	press(m, "enter", "t")
	rows := assertFrame(t, m, 100, 24)
	sideW, mainW, _ := m.columns()
	clock := regexp.MustCompile(`\d\d:\d\d$`)
	// The avatar pill reads as "  CAP  " with its round ends as spaces.
	avatar := regexp.MustCompile(`^  [A-Z][A-Z0-9]{0,2}  +\S`)
	headers, cut, counts := 0, 0, 0
	for _, row := range rows[headRows : len(rows)-1-composerRows] {
		cells := []rune(row)
		main := strings.TrimRight(pillCaps.Replace(string(cells[sideW:sideW+mainW])), " ")
		thread := strings.TrimRight(pillCaps.Replace(string(cells[sideW+mainW+1:])), " ")
		for _, cell := range []string{main, thread} {
			if avatar.MatchString(cell) {
				headers++
				if !clock.MatchString(cell) {
					t.Fatalf("header lost its time: %q", cell)
				}
				if strings.Contains(cell, "…") {
					cut++
				}
			}
		}
		cell := main
		if strings.Contains(cell, "repl") {
			if !regexp.MustCompile(`\d+ repl(y|ies)`).MatchString(cell) {
				t.Fatalf("reply count truncated: %q", cell)
			}
			counts++
		}
	}
	if headers == 0 || cut == 0 || counts == 0 {
		t.Fatalf("want headers, a shortened author, and reply counts:\n%s", strings.Join(rows, "\n"))
	}
}
