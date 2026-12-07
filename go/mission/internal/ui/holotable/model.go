// Package holotable is the mission chat TUI: a Bubble Tea v2 program over the
// bus port. It reads and writes only through bus.Store and never sees SQL.
package holotable

import (
	"context"
	"fmt"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

// Pane is one focusable region of the frame.
type Pane int

const (
	PaneSidebar Pane = iota
	PaneMain
	PaneThread
)

func (p Pane) String() string {
	return [...]string{"sidebar", "main", "thread"}[p]
}

// Mode is the vim-style input mode shown in the status bar.
type Mode int

const (
	ModeNormal Mode = iota
	ModeInsert
)

func (m Mode) String() string {
	if m == ModeInsert {
		return "INSERT"
	}
	return "NORMAL"
}

type entryKind int

const (
	entryInbox entryKind = iota
	entryActivity
	entryChannel
	entryHeading // a label or tree group; never selected
)

// sideRow is one sidebar line. Inbox, Activity and channels are selectable;
// headings (blank, CHANNELS, and tree groups) are not.
type sideRow struct {
	kind   entryKind
	label  string
	path   string
	depth  int
	unread int64
}

func (r sideRow) selectable() bool { return r.kind != entryHeading }

// item is one main-pane row: a root message with its reply count, or an
// inbox entry carrying its delivery reason.
type item struct {
	msg     bus.Message
	replies int
	reason  string
}

// Store results arrive as messages, so a slow store never blocks a key and
// S02's live updates can arrive the same way.
type (
	sidebarMsg struct {
		channels []bus.Channel
		unread   int
		err      error
	}
	itemsMsg struct {
		loc   string
		items []item
		err   error
	}
	threadMsg struct {
		id   int64
		msgs []bus.Message
		err  error
	}
)

// Model is the holotable program state.
type Model struct {
	ctx   context.Context
	store bus.Store
	actor string

	width, height int
	dark          bool
	pal           palette

	mode       Mode
	focus      Pane
	threadOpen bool
	help       bool
	helpOff    int // first help body row shown when the table is taller than the terminal
	pending    string

	side    []sideRow
	sideCur int // selected row in side
	current int // row of the open view; -1 until the sidebar loads

	items     []item
	loading   bool
	mainCur   int
	thread    []bus.Message
	threadID  int64 // the message whose thread is wanted
	threadCur int

	sideVP, mainVP, threadVP viewport.Model
	composer                 textarea.Model

	// errs holds the last error of each store source. An answer sets or
	// clears only its own source, so a good thread load never hides a failed
	// channel read.
	errs [numSources]error
}

// source names who owns an error shown in the status bar.
type source int

const (
	srcSidebar source = iota
	srcItems
	srcThread
	numSources
)

// Err is the first outstanding store error, in source order, or nil.
func (m *Model) Err() error {
	for _, err := range m.errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// New builds the model for actor over s. It touches no store: Init loads the
// sidebar and the first view, #general when it exists.
func New(ctx context.Context, s bus.Store, actor string) *Model {
	m := &Model{ctx: ctx, store: s, actor: actor, width: 80, height: 24, dark: true, focus: PaneMain, current: -1}
	m.sideVP, m.mainVP, m.threadVP = viewport.New(), viewport.New(), viewport.New()
	m.composer = textarea.New()
	m.composer.ShowLineNumbers = false
	m.composer.Prompt = "› "
	m.composer.Placeholder = "press i to write · sending arrives in S03"
	m.composer.KeyMap.InsertNewline.SetEnabled(false)
	m.composer.SetHeight(1)
	m.setPalette(true)
	m.sync()
	return m
}

// Run opens the holotable on the terminal until the user quits.
func Run(ctx context.Context, s bus.Store, actor string) error {
	_, err := tea.NewProgram(New(ctx, s, actor), tea.WithContext(ctx)).Run()
	return err
}

func (m *Model) setPalette(dark bool) {
	m.dark, m.pal = dark, newPalette(dark)
	st := textarea.DefaultStyles(dark)
	st.Cursor.Blink = false
	for _, s := range []*textarea.StyleState{&st.Focused, &st.Blurred} {
		s.CursorLine = lg.NewStyle()
		s.Base = lg.NewStyle()
		s.Placeholder = lg.NewStyle().Foreground(m.pal.muted)
		s.Text = lg.NewStyle().Foreground(m.pal.text)
	}
	st.Focused.Prompt = lg.NewStyle().Foreground(m.pal.insert)
	st.Blurred.Prompt = lg.NewStyle().Foreground(m.pal.faint)
	m.composer.SetStyles(st)
}

// Init asks the terminal for its background and loads the sidebar.
func (m *Model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, m.loadSidebar()) }

func (m *Model) loadSidebar() tea.Cmd {
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		channels, err := s.Channels(ctx, bus.ChannelFilter{Actor: actor})
		if err != nil {
			return sidebarMsg{err: err}
		}
		inbox, err := s.Inbox(ctx, bus.InboxQuery{Actor: actor, UnreadOnly: true})
		return sidebarMsg{channels: channels, unread: len(inbox), err: err}
	}
}

// loadItems reads the main pane for the open view.
func (m *Model) loadItems() tea.Cmd {
	if m.current < 0 {
		return nil
	}
	m.items, m.loading, m.mainCur = nil, true, 0
	ctx, s, actor, row, loc := m.ctx, m.store, m.actor, m.side[m.current], m.Location()
	return func() tea.Msg {
		items, err := fetchItems(ctx, s, actor, row)
		return itemsMsg{loc: loc, items: items, err: err}
	}
}

func fetchItems(ctx context.Context, s bus.Store, actor string, row sideRow) ([]item, error) {
	switch row.kind {
	case entryInbox:
		entries, err := s.Inbox(ctx, bus.InboxQuery{Actor: actor, Limit: 200})
		items := make([]item, 0, len(entries))
		for _, en := range entries {
			items = append(items, item{msg: en.Message, reason: en.Reason})
		}
		return items, err
	case entryActivity:
		head, err := s.Head(ctx)
		if err != nil || head == 0 {
			return nil, err
		}
		msgs, err := s.Read(ctx, bus.ReadFilter{Before: head + 1, Limit: 50})
		items := make([]item, 0, len(msgs))
		for _, msg := range msgs {
			items = append(items, item{msg: msg})
		}
		return items, err
	}
	msgs, err := s.Read(ctx, bus.ReadFilter{Channel: row.path})
	if err != nil {
		return nil, err
	}
	replies := map[int64]int{}
	for _, msg := range msgs {
		if msg.Re != 0 {
			replies[msg.Re]++
		}
	}
	var items []item
	for _, msg := range msgs {
		if msg.Re == 0 {
			items = append(items, item{msg: msg, replies: replies[msg.ID]})
		}
	}
	return items, nil
}

// loadThread reads the thread of the selected main-pane message.
func (m *Model) loadThread() tea.Cmd {
	m.thread, m.threadCur, m.threadID = nil, 0, 0
	if !m.threadOpen || len(m.items) == 0 {
		return nil
	}
	ctx, s, id := m.ctx, m.store, m.items[m.mainCur].msg.ID
	m.threadID = id
	return func() tea.Msg {
		msgs, err := s.Read(ctx, bus.ReadFilter{Thread: id})
		return threadMsg{id: id, msgs: msgs, err: err}
	}
}

// Update handles resizes, the background report, store results, and keys.
// Every path ends in sync, so View only draws what Update settled.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	m.sync()
	return m, cmd
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
	case tea.BackgroundColorMsg:
		m.setPalette(v.IsDark())
	case sidebarMsg:
		m.errs[srcSidebar] = v.err
		if v.err != nil {
			return nil
		}
		return m.applySidebar(v)
	case itemsMsg:
		if v.loc != m.Location() {
			return nil // a stale answer for a view the user already left
		}
		m.items, m.loading, m.errs[srcItems] = v.items, false, v.err
		m.mainCur = max(0, len(m.items)-1)
		return m.loadThread()
	case threadMsg:
		if v.id != m.threadID {
			return nil
		}
		m.thread, m.threadCur, m.errs[srcThread] = v.msgs, 0, v.err
	case tea.KeyPressMsg:
		return m.key(v)
	}
	return nil
}

// applySidebar rebuilds the sidebar rows, keeping the open view when it
// still exists, and loads the first view on the first answer.
func (m *Model) applySidebar(v sidebarMsg) tea.Cmd {
	prev := ""
	if m.current >= 0 {
		prev = m.Location()
	}
	m.side = []sideRow{{kind: entryInbox, label: "Inbox", unread: int64(v.unread)}, {kind: entryActivity, label: "Activity"}}
	if len(v.channels) > 0 {
		m.side = append(m.side, sideRow{kind: entryHeading}, sideRow{kind: entryHeading, label: "CHANNELS"})
	}
	for _, r := range flatten(buildTree(v.channels), 0, nil) {
		if r.node.Channel {
			m.side = append(m.side, sideRow{kind: entryChannel, label: "# " + r.node.Name, path: r.node.Path, depth: r.depth, unread: r.node.Unread})
		} else {
			m.side = append(m.side, sideRow{kind: entryHeading, label: r.node.Name + "/", depth: r.depth})
		}
	}
	want := -1
	for i, r := range m.side {
		if prev != "" {
			if m.locationOf(r) == prev {
				want = i
			}
			continue
		}
		if r.kind == entryChannel && (want < 0 || r.path == "general" && m.side[want].path != "general") {
			want = i
		}
	}
	if want < 0 {
		want = 0
	}
	m.current, m.sideCur = want, want
	if m.locationOf(m.side[want]) == prev {
		return nil
	}
	return m.loadItems()
}

// key applies one key press. Insert mode hands keys to the composer, and the
// help overlay swallows keys it does not use; ctrl+c quits from anywhere.
func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	if m.mode == ModeInsert {
		switch {
		case key.Matches(msg, binding(actQuit).Binding):
			return tea.Quit
		case key.Matches(msg, binding(actEscape).Binding):
			m.mode = ModeNormal
			m.composer.Blur()
			return nil
		}
		var cmd tea.Cmd
		m.composer, cmd = m.composer.Update(msg)
		return cmd
	}
	act, pending := resolve(m.pending, msg)
	m.pending = pending
	if act == actQuit {
		return tea.Quit
	}
	if m.help {
		switch act {
		case actDown:
			m.helpOff++
		case actUp:
			m.helpOff--
		case actHalfDown:
			m.helpOff += m.helpRows() / 2
		case actHalfUp:
			m.helpOff -= m.helpRows() / 2
		case actTop:
			m.helpOff = 0
		case actBottom:
			m.helpOff = 1 << 30
		}
		if b := binding(act); b.ClosesHelp {
			m.help = false
		}
		return nil
	}
	switch act {
	case actHelp:
		m.help, m.helpOff = true, 0
	case actBack:
		if !m.threadOpen {
			return tea.Quit
		}
		return m.toggleThread()
	case actInsert:
		m.mode, m.focus = ModeInsert, PaneMain
		return m.composer.Focus()
	case actFocusNext:
		m.cycleFocus(1)
	case actFocusPrev:
		m.cycleFocus(-1)
	case actOpen:
		return m.open()
	case actToggleThread:
		return m.toggleThread()
	case actDown:
		return m.moveBy(1)
	case actUp:
		return m.moveBy(-1)
	case actTop:
		return m.moveBy(-1 << 30)
	case actBottom:
		return m.moveBy(1 << 30)
	case actHalfDown:
		return m.moveBy(m.halfPage())
	case actHalfUp:
		return m.moveBy(-m.halfPage())
	}
	return nil
}

func (m *Model) panes() []Pane {
	if m.threadOpen {
		return []Pane{PaneSidebar, PaneMain, PaneThread}
	}
	return []Pane{PaneSidebar, PaneMain}
}

func (m *Model) cycleFocus(delta int) {
	ps := m.panes()
	for i, p := range ps {
		if p == m.focus {
			m.focus = ps[(i+delta+len(ps))%len(ps)]
			return
		}
	}
	m.focus = PaneMain
}

func (m *Model) toggleThread() tea.Cmd {
	m.threadOpen = !m.threadOpen
	if !m.threadOpen && m.focus == PaneThread {
		m.focus = PaneMain
	}
	return m.loadThread()
}

func (m *Model) open() tea.Cmd {
	switch m.focus {
	case PaneSidebar:
		m.focus = PaneMain
	case PaneMain:
		if len(m.items) == 0 {
			return nil
		}
		m.threadOpen, m.focus = true, PaneThread
		return m.loadThread()
	}
	return nil
}

// halfPage is half the focused pane's visible lines, counted in its rows.
func (m *Model) halfPage() int {
	switch m.focus {
	case PaneMain:
		return max(1, m.mainVP.Height()/2/itemLines)
	case PaneThread:
		return max(1, m.threadVP.Height()/2/3)
	}
	return max(1, m.sideVP.Height()/2)
}

func clampMove(pos, delta, n int) int { return max(0, min(n-1, pos+delta)) }

func (m *Model) moveBy(delta int) tea.Cmd {
	switch m.focus {
	case PaneSidebar:
		next := m.sideCur
		step := 1
		if delta < 0 {
			step = -1
		}
		// Walk selectable rows only, as far as delta allows.
		for moved := 0; moved != delta; moved += step {
			i := next + step
			for i >= 0 && i < len(m.side) && !m.side[i].selectable() {
				i += step
			}
			if i < 0 || i >= len(m.side) {
				break
			}
			next = i
		}
		if next == m.sideCur {
			return nil
		}
		m.sideCur, m.current = next, next
		return m.loadItems()
	case PaneMain:
		before := m.mainCur
		m.mainCur = clampMove(m.mainCur, delta, len(m.items))
		if m.mainCur != before {
			return m.loadThread()
		}
	case PaneThread:
		m.threadCur = clampMove(m.threadCur, delta, len(m.thread))
	}
	return nil
}

// Location names the open view the way the status bar shows it.
func (m *Model) Location() string {
	if m.current < 0 || m.current >= len(m.side) {
		return "loading…"
	}
	return m.locationOf(m.side[m.current])
}

func (m *Model) locationOf(r sideRow) string {
	switch r.kind {
	case entryInbox:
		return "inbox"
	case entryActivity:
		return "activity"
	case entryChannel:
		return "#" + r.path
	}
	return ""
}

func errorText(err error) string { return fmt.Sprintf("error: %v", err) }
