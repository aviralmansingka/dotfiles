package holotable

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

// composeStore is a bus with actors of two users, a channel with one
// thread, and #general, for the composer tests.
func composeStore(t *testing.T) (bus.Store, bus.Message, bus.Message) {
	t.Helper()
	s := tempStore(t)
	for _, a := range []string{"aviral/judge-bus-store-1", "ana/judge-x-1", "ana"} {
		post(t, s, bus.PostInput{Channel: "general", Author: a, Text: "here"})
	}
	root := post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/captain-bus-store", Text: "Plan for S03"})
	reply := post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/judge-bus-store-1", Text: "Looks right"})
	return s, root, reply
}

// last is the newest message of a channel.
func last(t *testing.T, s bus.Store, f bus.ReadFilter) bus.Message {
	t.Helper()
	msgs, err := s.Read(context.Background(), f)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("read %+v: %v, %d messages", f, err, len(msgs))
	}
	return msgs[len(msgs)-1]
}

func countText(t *testing.T, s bus.Store, text string) int {
	t.Helper()
	msgs, err := s.Read(context.Background(), bus.ReadFilter{Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return len(msgs)
}

// openBusStore opens #bus-store as aviral/commander with the main pane
// focused on its one thread.
func openBusStore(t *testing.T, s bus.Store) *Model {
	t.Helper()
	m := open(t, s, "aviral/commander", 160, 45)
	selectSide(t, m, "# bus-store")
	press(m, "enter")
	if m.view.path != "m/dotfiles/bus-store" || m.focus != PaneMain {
		t.Fatalf("setup: view %q focus %s", m.view.path, m.focus)
	}
	return m
}

// S03: i writes a root post in the open channel. /label adds a label to
// the draft, the mention resolves through the bus, and the composer clears
// once the post is stored.
func TestComposeRootPostWithLabelAndMention(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "/label", " ", "step=S03", "enter")
	if d := m.drafts[m.mainKey]; d == nil || d.labels["step"] != "S03" || m.composer.Value() != "" {
		t.Fatalf("/label did not label the draft: %+v %q", d, m.composer.Value())
	}
	// A step label shows as its value, as on a posted message.
	if rows := plain(m); !strings.Contains(rows[len(rows)-4], "   S03 ") {
		t.Fatalf("the draft's label is not shown over the composer:\n%s", strings.Join(plain(m), "\n"))
	}
	press(m, "@judge-bus-store-1", " ", "ship", " ", "it", "alt+enter", "second", " ", "line", "enter")
	got := last(t, s, bus.ReadFilter{Channel: "m/dotfiles/bus-store"})
	if got.Text != "@judge-bus-store-1 ship it\nsecond line" || got.Re != 0 || got.ReplyTo != 0 || got.Author != "aviral/commander" ||
		got.Labels["step"] != "S03" || !slices.Equal(got.Mentions, []string{"aviral/judge-bus-store-1"}) || got.IdempotencyKey == "" {
		t.Fatalf("stored %+v", got)
	}
	if m.composer.Value() != "" || m.mode != ModeNormal || m.drafts[m.mainKey] != nil && len(m.drafts[m.mainKey].labels) != 0 {
		t.Fatalf("the composer did not clear after the post: %q", m.composer.Value())
	}
	if rows := plain(m); strings.Contains(rows[len(rows)-4], "   S03 ") {
		t.Fatal("the posted draft's label is still shown")
	}
}

// S03: r replies in the selected root's thread; R in the thread quotes the
// selected reply (reply_to), and its quote shows over the Reply composer.
func TestReplyAndQuote(t *testing.T) {
	t.Parallel()
	s, root, reply := composeStore(t)
	m := openBusStore(t, s)
	press(m, "r")
	if !m.threadOpen || m.focus != PaneThread || m.mode != ModeInsert || !m.replying || !m.reply.Focused() {
		t.Fatalf("r: thread %v focus %s mode %s replying %v", m.threadOpen, m.focus, m.mode, m.replying)
	}
	press(m, "on", " ", "it", "enter")
	got := last(t, s, bus.ReadFilter{Thread: root.ID})
	if got.Text != "on it" || got.Re != root.ID || got.ReplyTo != 0 || got.Channel != "m/dotfiles/bus-store" {
		t.Fatalf("r stored %+v", got)
	}
	if m.reply.Value() != "" {
		t.Fatalf("the Reply composer kept %q after the post", m.reply.Value())
	}
	// R on the judge's reply quotes it.
	press(m, "esc")
	press(m, "gg")
	for i := 0; m.thread[m.threadCur].ID != reply.ID; i++ {
		if i == len(m.thread) {
			t.Fatal("the judge's reply is not in the thread")
		}
		press(m, "j")
	}
	press(m, "R")
	frame := strings.Join(plain(m), "\n")
	if !strings.Contains(frame, "↪ replying to  J01  Looks right") {
		t.Fatalf("no quote over the Reply composer:\n%s", frame)
	}
	press(m, "agreed", "enter")
	got = last(t, s, bus.ReadFilter{Thread: root.ID})
	if got.Text != "agreed" || got.Re != root.ID || got.ReplyTo != reply.ID {
		t.Fatalf("R stored %+v", got)
	}
	if strings.Contains(strings.Join(plain(m), "\n"), "↪ replying to") {
		t.Fatal("the quote outlived its post")
	}
	// R from the main pane quotes the root; esc drops the quote and keeps
	// the text.
	press(m, "esc", "shift+tab", "R", "draft")
	if d := m.drafts[m.threadKey]; d == nil || d.replyTo != root.ID {
		t.Fatalf("R on the root: %+v", d)
	}
	press(m, "esc")
	if d := m.drafts[m.threadKey]; d == nil || d.replyTo != 0 || m.reply.Value() != "draft" {
		t.Fatalf("esc: %+v %q", d, m.reply.Value())
	}
}

// S03: an unknown mention is not posted; the error shows under the
// composer, in red, with the closest actors, and the draft stays.
func TestUnknownMentionKeepsTheDraft(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "ping", " ", "@judge-bus-stor", " ", "now", "enter")
	if n := countText(t, s, "ping"); n != 0 {
		t.Fatalf("an unknown mention was posted %d times", n)
	}
	if m.composer.Value() != "ping @judge-bus-stor now" || m.mode != ModeInsert {
		t.Fatalf("the draft was not kept: %q", m.composer.Value())
	}
	rows := plain(m)
	sideW, mainW, _ := m.columns()
	var under []string
	for _, r := range rows {
		under = append(under, string([]rune(r)[sideW:sideW+mainW]))
	}
	text := strings.Join(under, "\n")
	at := strings.Index(text, "✗ unknown mention @judge-bus-stor: not sent")
	box := strings.LastIndex(text, "╰")
	if at < 0 || box < 0 || at < box || !strings.Contains(text[at:], "did you mean  J01  aviral/judge-bus-store-1") {
		t.Fatalf("no error under the composer with the closest actor:\n%s", text)
	}
	if !strings.Contains(m.Render(), m.pal.fg(m.pal.alert).Render("✗ unknown mention @judge-bus-stor: not sent")) {
		t.Fatal("the error is not in the alert colour")
	}
	// Fixed, it sends, and the error goes.
	m.composer.SetValue("ping @judge-bus-store-1 now")
	press(m, "enter")
	if n := countText(t, s, "ping"); n != 1 || strings.Contains(strings.Join(plain(m), "\n"), "unknown mention") {
		t.Fatalf("the fixed draft: %d posts", n)
	}
}

// S03: @ completes over the actors, the acting user's profiles first and
// by profile name, as the bus resolves them; # completes channel paths.
func TestCompletionCandidates(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "@")
	inserts := func() []string {
		if m.comp == nil {
			return nil
		}
		var out []string
		for _, c := range m.comp.cands {
			out = append(out, c.insert)
		}
		return out
	}
	want := []string{"captain", "judge-1", "ana", "ana/judge-x-1"}
	if got := inserts(); !slices.Equal(got, want) {
		t.Fatalf("@: %q, want %q", got, want)
	}
	press(m, "j")
	if got := inserts(); !slices.Equal(got, []string{"judge-1", "ana/judge-x-1"}) {
		t.Fatalf("@j: %q", got)
	}
	// The list sits over the messages, above the composer: a thin rounded
	// border, the actors with their role pills, the selection on the bar.
	frame := strings.Join(plain(m), "\n")
	if !strings.Contains(frame, "│  J01  aviral/judge-bus-store-1 │") || !strings.Contains(frame, "│  J01  ana/judge-x-1") {
		t.Fatalf("no completion list:\n%s", frame)
	}
	if !strings.Contains(m.Render(), bgSeq(m.pal.selBg)) {
		t.Fatal("the selected candidate is not on the selection bar")
	}
	press(m, "down", "tab")
	if m.composer.Value() != "@ana/judge-x-1 " || m.comp != nil {
		t.Fatalf("tab picked %q", m.composer.Value())
	}
	// The pick's space stands for a space typed after it.
	press(m, " ")
	if m.composer.Value() != "@ana/judge-x-1 " {
		t.Fatalf("a space after the pick doubled: %q", m.composer.Value())
	}
	press(m, "#bus")
	if got := inserts(); !slices.Equal(got, []string{"m/dotfiles/bus-store"}) {
		t.Fatalf("#bus: %q", got)
	}
	press(m, "enter")
	if m.composer.Value() != "@ana/judge-x-1 #m/dotfiles/bus-store " {
		t.Fatalf("enter picked %q", m.composer.Value())
	}
	// esc closes the list and stays in the composer; it stays closed for
	// that token.
	press(m, "@", "esc")
	if m.comp != nil || m.mode != ModeInsert {
		t.Fatal("esc did not close the list, or left the composer")
	}
	press(m, "a")
	if m.comp != nil {
		t.Fatal("the closed list reopened on the same token")
	}
	press(m, "esc")
	if m.mode != ModeNormal {
		t.Fatal("the second esc did not leave the composer")
	}
}

// lossy stores a post but loses its answer once, as a dropped connection
// after the commit would.
type lossy struct {
	bus.Store
	mu   sync.Mutex
	lose int
}

func (l *lossy) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	res, err := l.Store.Post(ctx, in)
	l.mu.Lock()
	defer l.mu.Unlock()
	if err == nil && l.lose > 0 {
		l.lose--
		return bus.PostResult{}, errors.New("connection lost")
	}
	return res, err
}

// S03: a send retried after an error reuses the draft's idempotency key,
// so a post whose answer was lost is not stored twice.
func TestRetriedSendNeverPostsTwice(t *testing.T) {
	t.Parallel()
	inner, _, _ := composeStore(t)
	s := &lossy{Store: inner, lose: 1}
	m := openBusStore(t, s)
	press(m, "i", "exactly", " ", "once", "enter")
	if m.composer.Value() != "exactly once" || m.mode != ModeInsert || !strings.Contains(strings.Join(plain(m), "\n"), "✗ connection lost") {
		t.Fatalf("a failed send did not keep the draft with its error: %q", m.composer.Value())
	}
	press(m, "enter")
	if n := countText(t, inner, "exactly once"); n != 1 {
		t.Fatalf("the retried send stored %d posts", n)
	}
	if m.composer.Value() != "" || strings.Contains(strings.Join(plain(m), "\n"), "connection lost") {
		t.Fatal("the retry that found the post did not clear the draft")
	}
	// The next draft has a key of its own.
	press(m, "i", "exactly", " ", "once", "enter")
	if n := countText(t, inner, "exactly once"); n != 2 {
		t.Fatalf("a new draft with the same text: %d posts", n)
	}
}

// S03: drafts belong to their channel and their thread. Leaving and coming
// back, by the sidebar or with ctrl+o, restores them.
func TestDraftsPersistPerChannelAndThread(t *testing.T) {
	t.Parallel()
	s, root, _ := composeStore(t)
	other := post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/captain-bus-store", Text: "Second thread"})
	m := openBusStore(t, s)
	press(m, "i", "for", " ", "bus-store", "esc")
	selectSide(t, m, "# general")
	press(m, "enter")
	if m.composer.Value() != "" {
		t.Fatalf("#general shows #bus-store's draft %q", m.composer.Value())
	}
	press(m, "i", "for", " ", "general", "esc", "ctrl+o")
	if m.view.path != "m/dotfiles/bus-store" || m.composer.Value() != "for bus-store" {
		t.Fatalf("ctrl+o to %s: draft %q", m.view.path, m.composer.Value())
	}
	selectSide(t, m, "# general")
	press(m, "enter")
	if m.composer.Value() != "for general" {
		t.Fatalf("#general lost its draft: %q", m.composer.Value())
	}
	// Threads: a reply draft stays with its thread.
	selectSide(t, m, "# bus-store")
	press(m, "enter")
	press(m, "gg")
	for i := 0; m.items[m.mainCur].msg.ID != root.ID; i++ {
		if i == len(m.items) {
			t.Fatal("the first thread is not listed")
		}
		press(m, "j")
	}
	press(m, "r", "half", " ", "a", " ", "reply", "esc", "shift+tab", "j")
	if m.threadID != other.ID || m.reply.Value() != "" {
		t.Fatalf("thread %d shows %q", m.threadID, m.reply.Value())
	}
	press(m, "k")
	if m.reply.Value() != "half a reply" {
		t.Fatalf("back on the first thread: %q", m.reply.Value())
	}
	selectSide(t, m, "# general")
	press(m, "enter", "ctrl+o")
	if m.threadID != root.ID || m.reply.Value() != "half a reply" {
		t.Fatalf("ctrl+o: thread %d draft %q", m.threadID, m.reply.Value())
	}
}

// S03: /new creates a channel and opens it in normal mode; --private
// makes it private.
func TestSlashNewCreatesAChannel(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "/new", " ", "m/dotfiles/fresh", " ", "--private", "enter")
	if m.view.path != "m/dotfiles/fresh" || m.mode != ModeNormal || m.replying || m.composer.Focused() || m.composer.Value() != "" {
		t.Fatalf("/new: view %q mode %s composer %q", m.view.path, m.mode, m.composer.Value())
	}
	chs, err := s.Channels(context.Background(), bus.ChannelFilter{IncludePrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range chs {
		found = found || c.Path == "m/dotfiles/fresh" && c.Private && c.CreatedBy == "aviral/commander"
	}
	if !found {
		t.Fatalf("no private m/dotfiles/fresh: %+v", chs)
	}
	press(m, "i", "first", "enter")
	if got := last(t, s, bus.ReadFilter{Channel: "m/dotfiles/fresh"}); got.Text != "first" {
		t.Fatalf("posted %+v", got)
	}
	press(m, "i", "/new", " ", "Bad Path", "enter")
	if m.mode != ModeInsert || !strings.Contains(strings.Join(plain(m), "\n"), "✗ /new PATH [--private]: one path") {
		t.Fatalf("a bad /new shows no error:\n%s", strings.Join(plain(m), "\n"))
	}
}

// S03: alt+enter and shift+enter break the line, and the composer grows
// with the draft; ctrl+e hands the draft to $EDITOR and takes back what it
// saved.
func TestNewlinesAndEditor(t *testing.T) {
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	before := m.mainRows()
	press(m, "i", "one", "shift+enter", "two", "alt+enter", "three")
	if m.composer.Value() != "one\ntwo\nthree" {
		t.Fatalf("newlines: %q", m.composer.Value())
	}
	if m.mainRows() != before-2 || !strings.Contains(strings.Join(plain(m), "\n"), "│ three") {
		t.Fatalf("the composer did not grow: %d rows, was %d", m.mainRows(), before)
	}
	t.Setenv("VISUAL", "printf 'from the editor\\n' >")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	ready, ok := cmd().(editReadyMsg)
	if !ok {
		t.Fatal("ctrl+e did not write the draft out")
	}
	if err := editorCommand(ready.path).Run(); err != nil {
		t.Fatal(err)
	}
	_, cmd = m.Update(editDoneMsg{key: ready.key, path: ready.path})
	drain(m, cmd)
	if m.composer.Value() != "from the editor" {
		t.Fatalf("after $EDITOR: %q", m.composer.Value())
	}
}

// S03: a sent reply shows through the live follow, as anyone's post does,
// once, and selected; the composer clears when the post is stored.
func TestSentReplyArrivesLive(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s, root, _ := composeStore(t)
	t.Cleanup(cancel)
	t.Setenv(StateEnv, filepath.Join(t.TempDir(), "holotable.json"))
	t.Setenv(MotionEnv, "off") // the frame is read once the reply lands
	m := New(ctx, s, "aviral/commander")
	rt := startRuntime(t, m)
	rt.send(tea.WindowSizeMsg{Width: 160, Height: 45})
	if _, ok := within(2*time.Second, func() bool { return strings.Contains(rt.frame(m), "# general") }); !ok {
		t.Fatalf("the holotable did not load:\n%s", rt.frame(m))
	}
	rt.do(func() {
		m.wantSel, m.wantOpen = root.ID, false
		rt.run(m.openView(view{kind: entryChannel, path: "m/dotfiles/bus-store"}))
		m.focus = PaneMain
	})
	if _, ok := within(2*time.Second, func() bool {
		ok := false
		rt.do(func() { ok = len(m.items) == 1 && m.items[0].msg.ID == root.ID })
		return ok
	}); !ok {
		t.Fatalf("#bus-store did not open:\n%s", rt.frame(m))
	}
	for _, k := range []string{"r", "live reply", "enter"} {
		for _, msg := range keyMsgs(k) {
			rt.send(msg)
		}
	}
	took, ok := within(2*time.Second, func() bool {
		ok := false
		rt.do(func() {
			ok = len(m.thread) == 3 && m.thread[2].Text == "live reply" && m.threadCur == 2 && m.reply.Value() == ""
		})
		return ok
	})
	if !ok {
		t.Fatalf("the reply did not arrive live:\n%s", rt.frame(m))
	}
	t.Logf("the sent reply arrived after %v", took)
	if n := strings.Count(rt.frame(m), "live reply"); n != 1 {
		t.Fatalf("the reply is drawn %d times", n)
	}
}

// viewLines is what a composer shows, row by row, without styling.
func viewLines(v string) []string {
	var out []string
	for _, l := range strings.Split(ansi.Strip(v), "\n") {
		out = append(out, strings.TrimRight(l, " "))
	}
	return out
}

// Review major 1: a multi-line draft shows every line from its first, with
// no blank row; ctrl+e's two lines too.
func TestComposerShowsEveryLine(t *testing.T) {
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "one", "alt+enter", "two")
	if got := viewLines(m.composer.View()); !slices.Equal(got, []string{"one", "two"}) {
		t.Fatalf("two lines show %q", got)
	}
	press(m, "shift+enter", "three")
	if got := viewLines(m.composer.View()); !slices.Equal(got, []string{"one", "two", "three"}) {
		t.Fatalf("three lines show %q", got)
	}
	frame := strings.Join(plain(m), "\n")
	if !strings.Contains(frame, "│ one ") || !strings.Contains(frame, "│ three ") {
		t.Fatalf("the box does not draw every line:\n%s", frame)
	}
	t.Setenv("VISUAL", "printf 'first\\nsecond\\n' >")
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	ready := cmd().(editReadyMsg)
	if err := editorCommand(ready.path).Run(); err != nil {
		t.Fatal(err)
	}
	_, cmd = m.Update(editDoneMsg{key: ready.key, path: ready.path})
	drain(m, cmd)
	if got := viewLines(m.composer.View()); m.composer.Value() != "first\nsecond" || !slices.Equal(got, []string{"first", "second"}) {
		t.Fatalf("after ctrl+e: %q shows %q", m.composer.Value(), got)
	}
}

// typeInto types keys into a composer as the model does: the key, then the
// fit sync makes.
func typeInto(ta *textarea.Model, fitted *string, w int, keys ...tea.KeyPressMsg) {
	for _, k := range keys {
		*ta, _ = ta.Update(k)
		fitComposer(ta, w, maxDraftRows, fitted)
	}
}

func runes(s string) []tea.KeyPressMsg {
	var out []tea.KeyPressMsg
	for _, r := range s {
		out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return out
}

// Review major 1: the box takes its rows from the textarea's own word
// wrap, and past the 5-row cap it scrolls only as far as the cursor needs.
func TestComposerWrapsAndScrollsByItsOwnRows(t *testing.T) {
	t.Parallel()
	ta, fitted := newComposer(""), ""
	ta.Focus()
	fitComposer(&ta, 20, maxDraftRows, &fitted)
	typeInto(&ta, &fitted, 20, runes("aaaa bbbbbbbbbbbbbbbb cccccccccccccccc")...)
	if got := viewLines(ta.View()); !slices.Equal(got, []string{"aaaa", "bbbbbbbbbbbbbbbb", "cccccccccccccccc"}) {
		t.Fatalf("a wrapped line at 20 shows %q", got)
	}

	ta, fitted = newComposer(""), ""
	ta.Focus()
	fitComposer(&ta, 20, maxDraftRows, &fitted)
	for i := 1; i <= 7; i++ {
		if i > 1 {
			typeInto(&ta, &fitted, 20, tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt})
		}
		typeInto(&ta, &fitted, 20, runes(fmt.Sprintf("line %d", i))...)
	}
	if got := viewLines(ta.View()); ta.Height() != maxDraftRows || !slices.Equal(got, []string{"line 3", "line 4", "line 5", "line 6", "line 7"}) {
		t.Fatalf("seven lines at the cap show %q (height %d)", got, ta.Height())
	}
	for range 6 {
		typeInto(&ta, &fitted, 20, tea.KeyPressMsg{Code: tea.KeyUp})
	}
	if got := viewLines(ta.View()); !slices.Equal(got, []string{"line 1", "line 2", "line 3", "line 4", "line 5"}) {
		t.Fatalf("the cursor on line 1 shows %q", got)
	}
	// Deleting the last lines leaves no blank rows under the rest.
	typeInto(&ta, &fitted, 20, tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyDown})
	ta.SetValue("line 1\nline 2")
	fitComposer(&ta, 20, maxDraftRows, &fitted)
	if got := viewLines(ta.View()); !slices.Equal(got, []string{"line 1", "line 2"}) {
		t.Fatalf("shrunk to two lines: %q", got)
	}
}

// Review major 2: a private channel stays listed for the actor who made it
// or posted in it, marked private; others' private channels stay hidden.
func TestPrivateChannelsStayFindable(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	ctx := context.Background()
	for _, p := range []string{"ops-posted", "ops-hidden"} {
		if err := s.CreateChannel(ctx, p, true, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	post(t, s, bus.PostInput{Channel: "ops-posted", Author: "aviral/commander", Text: "in here"})
	m := openBusStore(t, s)
	press(m, "i", "/new", " ", "m/dotfiles/secret", " ", "--private", "enter", "esc")
	selectSide(t, m, "# general")
	press(m, "enter")
	selectSide(t, m, "# secret")
	press(m, "enter")
	if m.view.path != "m/dotfiles/secret" {
		t.Fatalf("the private channel was not found again: %q", m.view.path)
	}
	side := strings.Join(sidebarRows(m), "\n")
	if !strings.Contains(side, "# secret private") || !strings.Contains(side, "# ops-posted private") || strings.Contains(side, "ops-hidden") {
		t.Fatalf("sidebar:\n%s", side)
	}
	if other := open(t, s, "ana/judge-x-1", 160, 45); strings.Contains(strings.Join(sidebarRows(other), "\n"), "secret") {
		t.Fatal("another actor lists the private channel")
	}
}

// Review minor: the suggestions are read from the bus's unknown-mention
// error. This pins the wording they depend on, so a change fails here.
func TestUnknownMentionWordingIsPinned(t *testing.T) {
	t.Parallel()
	actors := []bus.Actor{{ID: "aviral/judge-bus-store-1"}, {ID: "ana"}}
	_, err := bus.ResolveMentions("", "aviral/commander", "hi @judge-bus-stor and @nobody", actors)
	if !errors.Is(err, bus.ErrUnknownMention) {
		t.Fatalf("err %v", err)
	}
	got := unknownMention.FindAllStringSubmatch(err.Error(), -1)
	if len(got) != 2 || got[0][1] != "judge-bus-stor" || !strings.HasPrefix(got[0][2], "@aviral/judge-bus-store-1") || got[1][1] != "nobody" {
		t.Fatalf("the bus's wording changed; the suggestions cannot be read from %q (%q)", err, got)
	}
	m := &Model{}
	m.setPalette(true)
	rows := strings.Join(viewLines(strings.Join(m.errorRows(err, 120), "\n")), "\n")
	if !strings.Contains(rows, "did you mean "+ansi.Strip(m.badge("aviral/judge-bus-store-1"))+" aviral/judge-bus-store-1") {
		t.Fatalf("error rows:\n%s", rows)
	}
	_, err = bus.ResolveMentions("", "aviral/commander", "@x", nil)
	if g := unknownMention.FindStringSubmatch(err.Error()); g == nil || g[1] != "x" || g[2] != "" {
		t.Fatalf("no actors seen: %q (%q)", err, g)
	}
}

// Review minor: a mention and a tag on the unfocused selection (bg3, the
// mention's own fill) step up to bg5, so they keep a fill; on the focused
// bar they keep theirs.
func TestFillsOnTheSelection(t *testing.T) {
	t.Parallel()
	m := &Model{}
	m.setPalette(true)
	line := m.mentionPill(false, "@judge") + " " + m.tag(m.pal.solid, m.pal.accent, false, "S01")
	dim, focused := m.selected(line, 30, false), m.selected(line, 30, true)
	up := "48;" + sgrParams(m.pal.selBg)
	if !strings.Contains(dim, up+"m") && !strings.Contains(dim, up+";") {
		t.Fatal("the fills did not step up on the unfocused selection")
	}
	// The bar itself is bg3, so look at the row before the bar goes under.
	raised := m.pal.raise(m.pal.lift(line))
	for _, c := range []color.Color{m.pal.mentionBg, m.pal.solid} {
		if strings.Contains(raised, "48;"+sgrParams(c)) || strings.Contains(raised, "38;"+sgrParams(c)) {
			t.Fatalf("a fill of %s stayed on the unfocused bar", hexOf(c))
		}
		if !strings.Contains(focused, "48;"+sgrParams(c)) {
			t.Fatalf("the focused bar lost the fill %s", hexOf(c))
		}
	}
}
