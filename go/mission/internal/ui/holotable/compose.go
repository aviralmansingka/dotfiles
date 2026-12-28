package holotable

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

// The composer's own keys. They act only while a composer has the cursor,
// so they live outside Keymap, whose keys act in the panes; Keymap's Write
// rows list them in the help.
var (
	keySend     = key.NewBinding(key.WithKeys("enter"))
	keyNewline  = key.NewBinding(key.WithKeys("shift+enter", "alt+enter"))
	keyEditor   = key.NewBinding(key.WithKeys("ctrl+e"))
	keyPick     = key.NewBinding(key.WithKeys("tab", "enter"))
	keyCandNext = key.NewBinding(key.WithKeys("down", "ctrl+n"))
	keyCandPrev = key.NewBinding(key.WithKeys("up", "ctrl+p"))
)

const (
	// maxDraftRows is the most text rows a composer grows to; past it the
	// draft scrolls inside the box.
	maxDraftRows   = 5
	phoneDraftRows = 4
	sendCols       = 2
	sendHitCols    = 5
	// maxCands is the most candidates a completion list shows at once.
	maxCands = 6
)

// draft is one composer's unsent post: a channel's root post, or a reply in
// one thread. Drafts live in memory per channel and per thread, so leaving
// a channel or a thread, or going back with g o, keeps what was written.
// The text of the draft a composer shows lives in that composer; text holds
// it while the composer shows another draft.
type draft struct {
	text    string
	labels  map[string]string
	files   []bus.AttachmentInput // /attach
	replyTo int64                 // the quoted message, R
	// idem is the draft's idempotency key. It is kept until a post with it
	// succeeds, so a send retried after an error never posts twice.
	idem    string
	err     error // the last send's error, shown under the composer
	sending bool
}

func newIdem() string {
	var b [12]byte
	rand.Read(b[:])
	return "holotable-" + hex.EncodeToString(b[:])
}

// idle reports whether a draft holds nothing worth keeping.
func (d *draft) idle() bool {
	return d.text == "" && len(d.labels) == 0 && len(d.files) == 0 && d.replyTo == 0 && d.err == nil && !d.sending
}

// Composer results.
type (
	createdMsg struct {
		key, path string
		err       error
	}
	actorsMsg struct {
		actors []bus.Actor
		err    error
	}
	editReadyMsg struct{ key, path string }
	editDoneMsg  struct {
		key, path string
		err       error
	}
	editedMsg struct {
		key, text string
		err       error
	}
)

// mainDraftKey names the channel composer's draft: the open channel's.
// Other views have nowhere to post, so no draft.
func (m *Model) mainDraftKey() string {
	if m.opened && m.view.kind == entryChannel && m.view.path != "" {
		return "#" + m.view.path
	}
	return ""
}

// threadDraftKey names the Reply composer's draft: the open thread's.
func (m *Model) threadDraftKey() string {
	if h := m.commsMission(); h != "" {
		return "#m/" + h
	}
	if root := m.threadRoot(); root != 0 && m.threadOpen && m.view.kind != entryTasks {
		return "^" + strconv.FormatInt(root, 10)
	}
	return ""
}

// threadRoot is the root of the wanted thread: the loaded thread's first
// message, or the main-pane row it was opened from.
func (m *Model) threadRoot() int64 {
	if m.threadID <= 0 {
		return 0
	}
	if len(m.thread) > 0 && m.thread[0].Re == 0 {
		return m.thread[0].ID
	}
	for _, it := range m.items {
		if it.msg.ID == m.threadID && it.msg.Re != 0 {
			return it.msg.Re
		}
	}
	return m.threadID
}

// draft is the named draft, made on first use; nil for no name.
func (m *Model) draft(name string) *draft {
	if name == "" {
		return nil
	}
	d := m.drafts[name]
	if d == nil {
		d = &draft{idem: newIdem()}
		m.drafts[name] = d
	}
	return d
}

// tidy forgets a draft that holds nothing, unless a composer shows it.
func (m *Model) tidy(name string) {
	if d := m.drafts[name]; d != nil && d.idle() && name != m.mainKey && name != m.threadKey {
		delete(m.drafts, name)
	}
}

// syncDrafts puts each composer on the draft of where it is now: the open
// channel's and the open thread's. The draft it showed keeps its text.
func (m *Model) syncDrafts() {
	m.keepEdit()
	m.swapDraft(&m.composer, &m.mainKey, m.mainDraftKey())
	m.swapDraft(&m.reply, &m.threadKey, m.threadDraftKey())
}

func (m *Model) swapDraft(ta *textarea.Model, cur *string, want string) {
	if *cur == want {
		return
	}
	old := *cur
	if d := m.drafts[old]; d != nil || ta.Value() != "" && old != "" {
		m.draft(old).text = ta.Value()
	}
	ta.Reset()
	if d := m.drafts[want]; d != nil {
		ta.SetValue(d.text)
		d.text = ""
	}
	*cur = want
	m.tidy(old)
	m.comp = nil
}

// draftText is a draft's text, from its composer when one shows it.
func (m *Model) draftText(name string) string {
	switch {
	case name == "":
		return ""
	case name == m.mainKey:
		return m.composer.Value()
	case name == m.threadKey:
		return m.reply.Value()
	}
	if d := m.drafts[name]; d != nil {
		return d.text
	}
	return ""
}

func (m *Model) setDraftText(name, text string) {
	switch {
	case name == "":
	case name == m.mainKey:
		m.composer.SetValue(text)
	case name == m.threadKey:
		m.reply.SetValue(text)
	default:
		m.draft(name).text = text
	}
}

// writing is the composer with the cursor and its draft's name.
func (m *Model) writing() (*textarea.Model, string) {
	if m.replying {
		return &m.reply, m.threadKey
	}
	return &m.composer, m.mainKey
}

// startWriting puts the cursor in a composer: the thread's Reply composer
// when thread is set, else the channel's. It loads the actors for @
// completion.
func (m *Model) startWriting(thread bool) tea.Cmd {
	m.syncDrafts()
	m.mode, m.replying, m.comp, m.compOff = ModeInsert, thread, nil, ""
	m.freeMain, m.freeThread = nil, nil
	if thread {
		m.composer.Blur()
		return tea.Batch(m.reply.Focus(), m.loadActors())
	}
	m.reply.Blur()
	return tea.Batch(m.composer.Focus(), m.loadActors())
}

// stopWriting leaves the composer. The draft stays; a quote is dropped,
// since esc is how R is taken back.
func (m *Model) stopWriting() {
	m.cancelEdit()
	if m.replying {
		if d := m.drafts[m.threadKey]; d != nil {
			d.replyTo = 0
		}
	}
	m.mode, m.replying, m.comp, m.compOff = ModeNormal, false, nil, ""
	m.composer.Blur()
	m.reply.Blur()
}

// startReply is r and R: open the selected root's thread, or stay in the
// open one when the thread pane has focus, and write in its Reply
// composer. R also quotes the selected message.
func (m *Model) startReply(quote bool) tea.Cmd {
	var cmd tea.Cmd
	var quoted int64
	if m.focus == PaneThread && m.threadOpen {
		if m.threadCur < len(m.thread) {
			quoted, quote = m.thread[m.threadCur].ID, quote || m.commsMission() != ""
		}
	} else {
		if len(m.items) == 0 || m.mainCur >= len(m.items) {
			m.flash = "no message to reply to"
			return nil
		}
		sel := m.items[m.mainCur].msg.ID
		m.comms.mission = ""
		if !m.threadOpen || m.threadID != sel {
			m.threadOpen = true
			cmd = m.loadThread()
		}
		m.focus, quoted = PaneThread, sel
	}
	if quote && quoted != 0 {
		m.draft(m.threadDraftKey()).replyTo = quoted
	}
	return tea.Batch(cmd, m.startWriting(true))
}

// writeKey handles a key while a composer has the cursor: the completion
// list first, then send, $EDITOR, and the composer itself.
func (m *Model) writeKey(msg tea.KeyPressMsg) tea.Cmd {
	// A pick ends in a space; a space typed right after it is that space.
	picked := m.picked
	m.picked = false
	if picked && msg.Text == " " {
		return nil
	}
	if msg.Code == tea.KeyEscape {
		if m.comp != nil {
			m.compOff, m.comp = m.comp.at, nil
			return nil
		}
		m.stopWriting()
		return nil
	}
	if c := m.comp; c != nil {
		switch {
		case key.Matches(msg, keyCandNext):
			c.sel = (c.sel + 1) % len(c.cands)
			return nil
		case key.Matches(msg, keyCandPrev):
			c.sel = (c.sel + len(c.cands) - 1) % len(c.cands)
			return nil
		case key.Matches(msg, keyPick):
			m.pick()
			return nil
		}
	}
	switch {
	case key.Matches(msg, keySend):
		return m.send()
	case key.Matches(msg, keyEditor):
		return m.editDraft()
	}
	ta, _ := m.writing()
	var cmd tea.Cmd
	*ta, cmd = ta.Update(msg)
	m.complete()
	return tea.Batch(cmd, m.sendTyping())
}

// send posts the draft with the cursor, or runs its slash command. The
// mentions resolve through the bus over the actors seen; an unknown one
// rejects the post before it reaches the store, and the draft stays with
// the error under it. The composer clears only once the post is stored,
// and the post shows when the live follow reads it, as any other does.
func (m *Model) send() tea.Cmd {
	if m.editing != nil {
		return m.saveEdit()
	}
	ta, name := m.writing()
	d := m.draft(name)
	if d == nil {
		m.flash = "open a channel to write"
		return nil
	}
	if d.sending {
		return nil
	}
	text := strings.TrimRight(ta.Value(), " \t\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if cmd, ok := m.slash(name, d, strings.TrimSpace(text)); ok {
		return cmd
	}
	in := bus.PostInput{Author: m.actor, Text: text, Labels: maps.Clone(d.labels), Attachments: d.files, IdempotencyKey: d.idem}
	if m.replying {
		in.Re, in.ReplyTo = m.threadRoot(), d.replyTo
		in.Channel = m.threadChannel(in.Re)
		for _, msg := range m.thread {
			if m.commsMission() != "" && msg.ID == in.ReplyTo {
				in.Re = threadRoot(msg)
			}
		}
	} else {
		in.Channel = m.view.path
	}
	m.setDraftText(name, "")
	d.labels, d.files, d.replyTo, d.err, d.idem = nil, nil, 0, nil, newIdem()
	m.leaveSent(name)
	return m.enqueue(name, in)
}

// postResolved resolves in's mentions over the actors seen and posts it.
func postResolved(ctx context.Context, s bus.Store, in bus.PostInput) (int64, error) {
	actors, err := s.Actors(ctx)
	if err != nil {
		return 0, err
	}
	if in.Mentions, err = bus.ResolveMentions(in.Channel, in.Author, in.Text, actors); err != nil {
		return 0, err
	}
	res, err := s.Post(ctx, in)
	return res.Message.ID, err
}

func (m *Model) leaveSent(name string) {
	if _, writing := m.writing(); m.mode == ModeInsert && writing == name {
		m.stopWriting()
	}
}

// followPosted selects the actor's new post once a read brings it in.
func (m *Model) followPosted() {
	if m.posted == 0 {
		return
	}
	for i, msg := range m.thread {
		if msg.ID == m.posted {
			m.threadCur, m.posted = i, 0
			return
		}
	}
	for i, it := range m.items {
		if it.msg.ID == m.posted {
			m.mainCur, m.posted = i, 0
			return
		}
	}
}

// slash runs a composer command: /label k=v adds labels to the draft (an
// empty value removes one), and /new PATH [--private] creates a channel
// and opens it. Any other text is a post, slash or not.
func (m *Model) slash(name string, d *draft, text string) (tea.Cmd, bool) {
	fields := strings.Fields(text)
	switch fields[0] {
	case "/label":
		if len(fields) < 2 {
			d.err = errors.New("/label k=v: name a label")
			return nil, true
		}
		labels := maps.Clone(d.labels)
		if labels == nil {
			labels = map[string]string{}
		}
		for _, f := range fields[1:] {
			k, v, ok := strings.Cut(f, "=")
			if !ok || k == "" {
				d.err = fmt.Errorf("/label %s: want k=v", f)
				return nil, true
			}
			if v == "" {
				delete(labels, k)
			} else {
				labels[k] = v
			}
		}
		if err := bus.ValidLabels(labels, false); err != nil {
			d.err = err
			return nil, true
		}
		if len(labels) == 0 {
			labels = nil
		}
		d.labels, d.err = labels, nil
		m.setDraftText(name, "")
		return nil, true
	case "/attach":
		m.attachFiles(name, d, fields[1:])
		return nil, true
	case "/later":
		return m.later(name, d, m.replying, strings.TrimPrefix(text, "/later")), true
	case "/new":
		cmd, err := m.newChannel(name, fields[1:])
		d.sending, d.err = err == nil, err
		return cmd, true
	}
	return nil, false
}

func (m *Model) newChannel(key string, fields []string) (tea.Cmd, error) {
	path, private := "", false
	for _, f := range fields {
		switch {
		case f == "--private":
			private = true
		case path == "":
			path = strings.TrimPrefix(f, "#")
		default:
			return nil, errors.New("a new channel takes one PATH and --private")
		}
	}
	if path == "" {
		return nil, errors.New("name the new channel: PATH [--private]")
	}
	if err := bus.ValidChannel(path); err != nil {
		return nil, err
	}
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		return createdMsg{key: key, path: path, err: s.CreateChannel(ctx, path, private, actor)}
	}, nil
}

// applyCreated opens a channel /new made.
func (m *Model) applyCreated(v createdMsg) tea.Cmd {
	d := m.drafts[v.key]
	if d != nil {
		d.sending, d.err = false, v.err
	}
	if v.err != nil {
		if d == nil {
			m.flash = v.err.Error()
		}
		return nil
	}
	m.setDraftText(v.key, "")
	m.leaveSent(v.key)
	m.tidy(v.key)
	m.threadOpen = false
	m.focus = PaneMain
	return tea.Batch(m.loadSidebar(), m.openView(view{kind: entryChannel, path: v.path}))
}

func (m *Model) loadActors() tea.Cmd {
	ctx, s := m.ctx, m.store
	return func() tea.Msg {
		actors, err := s.Actors(ctx)
		return actorsMsg{actors: actors, err: err}
	}
}

// editDraft is ctrl+e: the draft goes to a temporary file, $VISUAL or
// $EDITOR (vi without either) runs on it in the terminal, and what it saved
// comes back as the draft.
func (m *Model) editDraft() tea.Cmd {
	ta, name := m.writing()
	if name == "" {
		return nil
	}
	text := ta.Value()
	return func() tea.Msg {
		f, err := os.CreateTemp("", "holotable-*.md")
		if err != nil {
			return editedMsg{key: name, err: err}
		}
		_, err = f.WriteString(text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(f.Name())
			return editedMsg{key: name, err: err}
		}
		return editReadyMsg{key: name, path: f.Name()}
	}
}

// editorCommand runs the user's editor on path; the editor may carry
// arguments ("code -w").
func editorCommand(path string) *exec.Cmd {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	return exec.Command("sh", "-c", editor+` "$1"`, "holotable-editor", path)
}

func (m *Model) updateCompose(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case sentMsg:
		return m.applySent(v), true
	case createdMsg:
		return m.applyCreated(v), true
	case actorsMsg:
		if v.err == nil {
			m.actors = v.actors
			if m.mode == ModeJump && m.jump.search {
				return m.runSearch(), true
			} else if m.mode == ModeJump {
				m.refreshJump()
			} else {
				m.complete()
			}
		}
		return nil, true
	case editReadyMsg:
		key, path := v.key, v.path
		return tea.ExecProcess(editorCommand(path), func(err error) tea.Msg {
			return editDoneMsg{key: key, path: path, err: err}
		}), true
	case editDoneMsg:
		return func() tea.Msg {
			b, err := os.ReadFile(v.path)
			os.Remove(v.path)
			if v.err != nil {
				err = v.err
			}
			return editedMsg{key: v.key, text: strings.TrimSuffix(string(b), "\n"), err: err}
		}, true
	case editedMsg:
		if v.err != nil {
			if d := m.draft(v.key); d != nil {
				d.err = fmt.Errorf("editor: %w", v.err)
			}
			return nil, true
		}
		m.setDraftText(v.key, v.text)
		return nil, true
	}
	return nil, false
}

// cand is one completion candidate: the text that replaces the token, and
// the actor or channel it stands for.
type cand struct {
	insert string
	actor  string // an actor's id, for its role pill
	path   string // a channel's path
	file   bool   // a path after /attach
}

// completion is the open list under an @ or # token being typed.
type completion struct {
	sigil string
	token string
	at    string // where the token starts, so esc keeps it closed there
	cands []cand
	sel   int
}

// completeToken is an @ or # token ending at the cursor, as the bus finds
// mentions: after a start of line or a character that cannot be in a name.
var completeToken = regexp.MustCompile(`(?:^|[^A-Za-z0-9._/@#-])([@#])([A-Za-z0-9._/-]*)$`)

// attachToken is the path being typed after /attach.
var attachToken = regexp.MustCompile(`^/attach\s+(?:\S+\s+)*(\S*)$`)

// complete opens, narrows or closes the completion list for the token at
// the cursor. A list closed with esc stays closed for that token.
func (m *Model) complete() {
	ta, _ := m.writing()
	lines := strings.Split(ta.Value(), "\n")
	row := min(ta.Line(), len(lines)-1)
	line := []rune(lines[row])
	before := string(line[:min(ta.Column(), len(line))])
	g := completeToken.FindStringSubmatch(before)
	if f := attachToken.FindStringSubmatch(before); f != nil {
		g = []string{f[0], "", f[1]}
	}
	if g == nil {
		m.comp, m.compOff = nil, ""
		return
	}
	at := fmt.Sprintf("%d:%d", row, len([]rune(before))-len([]rune(g[2]))-1)
	if at == m.compOff {
		return
	}
	m.compOff = ""
	cands := fileCands(g[2])
	if g[1] != "" {
		cands = m.candidates(g[1], g[2])
	}
	if len(cands) == 0 || len(cands) == 1 && cands[0].insert == g[2] {
		m.comp = nil
		return
	}
	sel := 0
	if c := m.comp; c != nil && c.at == at && c.sel < len(c.cands) {
		for i, x := range cands {
			if x == c.cands[c.sel] {
				sel = i
			}
		}
	}
	m.comp = &completion{sigil: g[1], token: g[2], at: at, cands: cands, sel: sel}
}

// candidates lists what a token completes to. @ goes over the actors seen,
// the acting user's own profiles first, written as the bus reads them (a
// profile of one's own user by its name alone); # goes over channel paths.
// Prefix matches come before others.
func (m *Model) candidates(sigil, token string) []cand {
	tok := strings.ToLower(token)
	type ranked struct {
		c    cand
		rank int
	}
	var out []ranked
	match := func(full, short string) int {
		full, short = strings.ToLower(full), strings.ToLower(short)
		switch {
		case strings.HasPrefix(short, tok) || strings.HasPrefix(full, tok):
			return 0
		case strings.Contains(full, tok):
			return 1
		}
		return -1
	}
	if sigil == "@" {
		user, channel := m.actingUser(), m.composeChannel()
		for _, a := range m.actors {
			if a.ID == m.actor {
				continue
			}
			u, profile, ok := strings.Cut(a.ID, "/")
			own := ok && u == user
			insert := a.ID
			if own {
				insert = profile
			}
			short, crew := bus.CrewShort(channel, a.ID)
			crew = crew && own
			if crew {
				insert = short
			}
			r := match(a.ID, insert)
			if r < 0 {
				continue
			}
			switch {
			case crew && short == "captain":
				r -= 6
			case crew:
				r -= 4
			case !own:
				r += 2
			}
			out = append(out, ranked{cand{insert: insert, actor: a.ID}, r})
		}
	} else {
		for _, ch := range m.channels {
			if r := match(ch.Path, channelName(ch.Path)); r >= 0 {
				out = append(out, ranked{cand{insert: ch.Path, path: ch.Path}, r})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b ranked) int { return a.rank - b.rank })
	cands := make([]cand, len(out))
	for i, r := range out {
		cands[i] = r.c
	}
	return cands
}

func (m *Model) composeChannel() string {
	if m.replying {
		return m.threadChannel(m.threadRoot())
	}
	if m.view.kind == entryChannel {
		return m.view.path
	}
	return ""
}

// pick replaces the token with the selected candidate and a space.
func (m *Model) pick() {
	c := m.comp
	m.comp = nil
	if c == nil || len(c.cands) == 0 {
		return
	}
	ta, _ := m.writing()
	for range []rune(c.token) {
		*ta, _ = ta.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	if pick := c.cands[c.sel].insert; c.sigil == "" && strings.HasSuffix(pick, "/") {
		ta.InsertString(pick)
		m.complete() // into the directory
		return
	}
	ta.InsertString(c.cands[c.sel].insert + " ")
	m.picked = true
}

// fitComposer sizes a composer to its draft as the textarea itself wraps
// it: one row per wrapped row, at least one and at most maxDraftRows. It
// runs when the draft or the width changed, after the key that changed it,
// so it also undoes the scroll that key made in the old height: with the
// rows all showing, the view starts at the first; past the cap, it scrolls
// no further than keeps the cursor's row in sight. fitted holds what the
// last fit was for.
func fitComposer(ta *textarea.Model, w, most int, fitted *string) {
	ta.SetWidth(max(1, w))
	key := strconv.Itoa(ta.Width()) + "\x00" + strconv.Itoa(most) + "\x00" + ta.Value()
	if *fitted == key {
		return
	}
	*fitted = key
	row, col := ta.Line(), ta.Column()
	ta.MoveToBegin()
	rows := 0
	for {
		rows += max(1, ta.LineInfo().Height)
		if ta.Line() >= ta.LineCount()-1 {
			break
		}
		ta.CursorEnd()
		ta.CursorDown()
	}
	h := max(1, min(rows, most))
	ta.MoveToBegin() // the view back at the top
	ta.SetHeight(h)
	for ta.Line() < row {
		ta.CursorEnd()
		ta.CursorDown()
	}
	ta.SetCursorColumn(col)
	ta.SetHeight(h) // scrolls just far enough for the cursor's row
}

// dock is what sits under a pane's list: the quote being replied to, the
// draft's labels, the composer box, and the last send's error.
func (m *Model) dock(w int, thread bool) []string {
	ta, name, focused := &m.composer, m.mainKey, m.mode == ModeInsert && !m.replying
	if thread {
		ta, name, focused = &m.reply, m.threadKey, m.mode == ModeInsert && m.replying
	}
	if thread && m.mode == ModeLabel && m.covered() {
		return m.composerBox(w, m.filter.View(), true, "")
	}
	d := m.drafts[name]
	var lines []string
	typing := m.typingRow(thread, w)
	if m.barShown(thread) {
		bar := m.actionBar(w)
		if len(bar) > 1 {
			lines = append(lines, bar[0])
			lines = append(lines, typing...)
			lines = append(lines, bar[1:]...)
		} else {
			lines = append(lines, typing...)
			lines = append(lines, bar...)
		}
		lines = append(lines, m.scheduledRows(thread, w)...)
	} else {
		lines = append(lines, m.scheduledRows(thread, w)...)
		lines = append(lines, typing...)
	}
	if e := m.editing; e != nil && e.thread == thread {
		mu := m.pal.fg(m.pal.muted)
		lines = append(lines, fit("  "+mu.Render(fmt.Sprintf("✎ editing message %d · enter saves · esc cancels", e.id)), w))
		d = nil
	}
	if d != nil && d.replyTo != 0 {
		lines = append(lines, m.quoteRow(d.replyTo, w))
	}
	if d != nil && len(d.labels) > 0 {
		lines = append(lines, fit("  "+strings.Join(m.labels(bus.Message{Labels: d.labels}), " "), w))
	}
	if d != nil && len(d.files) > 0 {
		lines = append(lines, m.draftFileRow(d.files, w))
	}
	box := m.composerBox(w, ta.View(), focused, m.sendMark(name, ta.Value()))
	if note := m.draftNote(thread, ta.Value()); note != "" {
		box[0] = fit(" "+m.notedTopEdge(max(4, w-2), note, focused), w)
	}
	lines = append(lines, box...)
	if d != nil && d.err != nil {
		lines = append(lines, m.errorRows(d.err, w)...)
	}
	return lines
}

func (m *Model) draftRows() int {
	if m.phone() {
		return phoneDraftRows
	}
	return maxDraftRows
}

func (m *Model) sendW() int {
	if m.phone() {
		return sendCols
	}
	return 0
}

func (m *Model) sendMark(name, text string) string {
	switch {
	case !m.phone() || name == "":
		return ""
	case strings.TrimSpace(text) == "":
		return m.pal.fg(m.pal.faint).Render("➤")
	}
	return m.pal.fg(m.pal.accent).Bold(true).Render("➤")
}

func (m *Model) promptMark() string {
	if !m.phone() || m.mode == ModeJump {
		return ""
	}
	return m.sendMark("prompt", m.filter.Value())
}

func (m *Model) tapSend(thread bool) tea.Cmd {
	ta, name := &m.composer, m.mainKey
	if thread {
		ta, name = &m.reply, m.threadKey
	}
	if name == "" {
		return nil
	}
	if strings.TrimSpace(ta.Value()) == "" {
		if m.mode == ModeInsert {
			return nil
		}
		if thread {
			m.focus = PaneThread
		} else {
			m.focus = PaneMain
		}
		return m.insert()
	}
	if m.mode == ModeInsert && m.replying == thread {
		return m.send()
	}
	m.stopWriting()
	m.replying = thread
	cmd := m.send()
	m.replying = false
	return cmd
}

// quoteRow names the message R quotes, above the Reply composer.
func (m *Model) quoteRow(id int64, w int) string {
	mu := m.pal.fg(m.pal.muted)
	for _, msg := range m.thread {
		if msg.ID == id {
			text, _, _ := strings.Cut(msg.Text, "\n")
			return fit("  "+mu.Render("↪ replying to ")+m.badge(msg.Author)+" "+mu.Render(text), w)
		}
	}
	return fit("  "+mu.Render(fmt.Sprintf("↪ replying to message %d", id)), w)
}

// unknownMention reads the bus's unknown-mention error: each token, and
// the closest actors it names.
var unknownMention = regexp.MustCompile(`@(\S+) \([^;)]*; (?:closest: ([^)]*)|[^)]*)\)`)

// errorRows is a send's error under the composer, in the alert colour. An
// unknown mention names the token and suggests the closest actors, each
// with its role pill.
func (m *Model) errorRows(err error, w int) []string {
	alert, mu := m.pal.fg(m.pal.alert), m.pal.fg(m.pal.muted)
	var rows []string
	if errors.Is(err, bus.ErrUnknownMention) {
		for _, g := range unknownMention.FindAllStringSubmatch(err.Error(), 2) {
			rows = append(rows, fit("  "+alert.Render("✗ unknown mention @"+g[1]+": not sent"), w))
			if g[2] == "" {
				continue
			}
			var sugg []string
			for i, id := range strings.Split(g[2], ", ") {
				if i == 3 {
					break
				}
				id = strings.TrimPrefix(id, "@")
				sugg = append(sugg, m.badge(id)+" "+m.pal.fg(m.pal.text).Render(id))
			}
			rows = append(rows, fit("    "+mu.Render("did you mean ")+strings.Join(sugg, "  "), w))
		}
		if len(rows) > 0 {
			return rows
		}
	}
	for i, line := range wrapWords("✗ "+err.Error(), max(1, w-2)) {
		if i == 3 {
			break
		}
		rows = append(rows, fit("  "+alert.Render(line), w))
	}
	return rows
}

// popup draws the completion list over the bottom of a pane's list, just
// above its composer: a thin rounded border on the terminal's background
// (no fill of its own),
// the selected candidate on the selection bar, actors with their role pill.
func (m *Model) popup(list []string, w int, thread bool) {
	c := m.comp
	if c == nil || m.mode != ModeInsert || m.replying != thread {
		return
	}
	m.listBox(list, w, m.completionRows(), c.sel)
}

func (m *Model) completionRows() []string {
	var rows []string
	for _, x := range m.comp.cands {
		if x.actor != "" {
			rows = append(rows, " "+m.badge(x.actor)+" "+m.pal.fg(m.pal.text).Render(x.actor)+" ")
		} else if x.file {
			rows = append(rows, " "+m.pal.fg(m.pal.text).Render(x.insert)+" ")
		} else {
			rows = append(rows, " "+m.pal.fg(m.pal.muted).Render("#")+" "+m.pal.fg(m.pal.text).Render(x.path)+" ")
		}
	}
	return rows
}

func listBoxLayout(all []string, w, h, sel int) (first, n, inner int) {
	n = min(len(all), maxCands, max(0, h-2))
	first = max(0, min(sel-n+1, len(all)-n))
	for _, row := range all[first : first+n] {
		inner = max(inner, lg.Width(row))
	}
	return first, n, min(inner, w-4)
}

func (m *Model) pickBox(all []string, w, h, sel int) []string {
	first, n, inner := listBoxLayout(all, w, h, sel)
	if inner < 4 {
		return nil
	}
	es := m.pal.fg(m.frameColor(true))
	box := []string{es.Render("╭" + strings.Repeat("─", inner) + "╮")}
	for i, row := range all[first : first+n] {
		if first+i == sel {
			row = m.selected(row, inner, true)
		} else {
			row = fit(row, inner)
		}
		box = append(box, es.Render("│")+row+es.Render("│"))
	}
	return append(box, es.Render("╰"+strings.Repeat("─", inner)+"╯"))
}

// listBox draws a pick list over the bottom of a pane's list: at most
// maxCands rows scrolled to keep sel in sight, the selected one on the
// selection bar. The completion list and the jump list share it.
func (m *Model) listBox(list []string, w int, all []string, sel int) {
	box := m.pickBox(all, w, len(list), sel)
	// The rows it covers are cleared beside it too, so no message shows
	// cut in half next to the list.
	top := len(list) - len(box)
	for i, row := range box {
		list[top+i] = fit(" "+row, w)
	}
}

// newComposer is a composer's textarea: no prompt or line numbers, one row
// to start, and the newline on alt+enter and shift+enter (enter sends).
func newComposer(placeholder string) textarea.Model {
	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	ta.Placeholder = placeholder
	ta.KeyMap.InsertNewline = keyNewline
	ta.SetHeight(1)
	return ta
}
