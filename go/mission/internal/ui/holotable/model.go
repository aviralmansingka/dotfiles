// Package holotable is the mission chat TUI: a Bubble Tea v2 program over the
// bus port. It reads and writes only through bus.Store and never sees SQL.
package holotable

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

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
)

// sideEntry is one sidebar row: Inbox, Activity, or a channel.
type sideEntry struct {
	kind   entryKind
	path   string
	unread int64
}

// item is one main-pane row: a root message with its reply count, or an
// inbox entry carrying its delivery reason.
type item struct {
	msg     bus.Message
	replies int
	reason  string
}

// cursor is a selection plus the first visible line of its pane.
type cursor struct{ pos, off int }

func (c *cursor) move(delta, n int) {
	c.pos = max(0, min(n-1, c.pos+delta))
}

// Model is the holotable program state.
type Model struct {
	ctx   context.Context
	store bus.Store
	actor string

	width, height int
	pal           palette

	mode       Mode
	focus      Pane
	threadOpen bool
	help       bool
	pending    string

	side    []sideEntry
	sideCur cursor
	current int // index into side of the open view

	items   []item
	mainCur cursor

	thread    []bus.Message
	threadCur cursor

	err error
}

// New builds the model for actor over s and loads the first view: #general
// when it exists, else the first channel, else the inbox.
func New(ctx context.Context, s bus.Store, actor string) (*Model, error) {
	m := &Model{ctx: ctx, store: s, actor: actor, width: 80, height: 24, pal: newPalette(true), focus: PaneMain}
	if err := m.loadSidebar(); err != nil {
		return nil, err
	}
	for i := len(m.side) - 1; i >= 0; i-- {
		if e := m.side[i]; e.kind == entryChannel && (e.path == "general" || m.side[m.current].path != "general") {
			m.current = i
		}
	}
	m.sideCur.pos = m.current
	m.openCurrent()
	return m, m.err
}

// Run opens the holotable on the terminal until the user quits.
func Run(ctx context.Context, s bus.Store, actor string) error {
	m, err := New(ctx, s, actor)
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(m, tea.WithContext(ctx)).Run()
	return err
}

func (m *Model) loadSidebar() error {
	channels, err := m.store.Channels(m.ctx, bus.ChannelFilter{Actor: m.actor})
	if err != nil {
		return err
	}
	inbox, err := m.store.Inbox(m.ctx, bus.InboxQuery{Actor: m.actor, UnreadOnly: true})
	if err != nil {
		return err
	}
	m.side = []sideEntry{{kind: entryInbox, unread: int64(len(inbox))}, {kind: entryActivity}}
	for _, c := range channels {
		m.side = append(m.side, sideEntry{kind: entryChannel, path: c.Path, unread: c.Unread})
	}
	return nil
}

// openCurrent loads the main pane for the selected sidebar entry. The cursor
// starts on the newest row, as in any chat.
func (m *Model) openCurrent() {
	m.items, m.err = m.loadItems(m.side[m.current])
	m.mainCur = cursor{pos: max(0, len(m.items)-1)}
	if m.threadOpen {
		m.loadThread()
	}
}

func (m *Model) loadItems(e sideEntry) ([]item, error) {
	switch e.kind {
	case entryInbox:
		entries, err := m.store.Inbox(m.ctx, bus.InboxQuery{Actor: m.actor, Limit: 200})
		items := make([]item, 0, len(entries))
		for _, en := range entries {
			items = append(items, item{msg: en.Message, reason: en.Reason})
		}
		return items, err
	case entryActivity:
		head, err := m.store.Head(m.ctx)
		if err != nil || head == 0 {
			return nil, err
		}
		msgs, err := m.store.Read(m.ctx, bus.ReadFilter{Before: head + 1, Limit: 50})
		items := make([]item, 0, len(msgs))
		for _, msg := range msgs {
			items = append(items, item{msg: msg})
		}
		return items, err
	}
	msgs, err := m.store.Read(m.ctx, bus.ReadFilter{Channel: e.path})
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
func (m *Model) loadThread() {
	m.thread, m.threadCur = nil, cursor{}
	if len(m.items) == 0 {
		return
	}
	msgs, err := m.store.Read(m.ctx, bus.ReadFilter{Thread: m.items[m.mainCur.pos].msg.ID})
	if err != nil {
		m.err = err
		return
	}
	m.thread = msgs
}

// Init asks the terminal for its background so the palette can adapt.
func (m *Model) Init() tea.Cmd { return tea.RequestBackgroundColor }

// Update handles resizes, the background report, and keys.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
	case tea.BackgroundColorMsg:
		m.pal = newPalette(v.IsDark())
	case tea.KeyPressMsg:
		return m, m.key(v.String())
	}
	return m, nil
}

// key applies one key press. Insert mode and the help overlay swallow keys
// they do not use, so a stray key never acts behind them.
func (m *Model) key(k string) tea.Cmd {
	act, pending := resolve(m.pending, k)
	m.pending = pending
	if act == actQuit {
		return tea.Quit
	}
	if m.mode == ModeInsert {
		if act == actEscape {
			m.mode = ModeNormal
		}
		return nil
	}
	if m.help {
		if act == actHelp || act == actEscape || act == actBack {
			m.help = false
		}
		return nil
	}
	switch act {
	case actHelp:
		m.help = true
	case actBack:
		if !m.threadOpen {
			return tea.Quit
		}
		m.toggleThread()
	case actInsert:
		m.mode, m.focus = ModeInsert, PaneMain
	case actFocusNext:
		m.cycleFocus(1)
	case actFocusPrev:
		m.cycleFocus(-1)
	case actOpen:
		m.open()
	case actToggleThread:
		m.toggleThread()
	case actDown:
		m.moveBy(1)
	case actUp:
		m.moveBy(-1)
	case actTop:
		m.moveTo(0)
	case actBottom:
		m.moveTo(1 << 30)
	case actHalfDown:
		m.moveBy(m.halfPage())
	case actHalfUp:
		m.moveBy(-m.halfPage())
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

func (m *Model) toggleThread() {
	m.threadOpen = !m.threadOpen
	if m.threadOpen {
		m.loadThread()
	} else if m.focus == PaneThread {
		m.focus = PaneMain
	}
}

func (m *Model) open() {
	switch m.focus {
	case PaneSidebar:
		m.focus = PaneMain
	case PaneMain:
		if len(m.items) == 0 {
			return
		}
		m.threadOpen = true
		m.loadThread()
		m.focus = PaneThread
	}
}

// halfPage is half the focused pane's visible rows, counted in its rows.
func (m *Model) halfPage() int {
	_, bodyH := m.bodySize()
	per := 1
	if m.focus == PaneMain {
		per = itemLines
	} else if m.focus == PaneThread {
		per = 3
	}
	return max(1, (bodyH-2)/2/per)
}

func (m *Model) moveTo(pos int) { m.moveBy(pos - m.focusedCursor().pos) }

func (m *Model) focusedCursor() *cursor {
	switch m.focus {
	case PaneSidebar:
		return &m.sideCur
	case PaneThread:
		return &m.threadCur
	}
	return &m.mainCur
}

func (m *Model) moveBy(delta int) {
	switch m.focus {
	case PaneSidebar:
		m.sideCur.move(delta, len(m.side))
		if m.sideCur.pos != m.current {
			m.current = m.sideCur.pos
			m.openCurrent()
		}
	case PaneMain:
		before := m.mainCur.pos
		m.mainCur.move(delta, len(m.items))
		if m.threadOpen && m.mainCur.pos != before {
			m.loadThread()
		}
	case PaneThread:
		m.threadCur.move(delta, len(m.thread))
	}
}

// Location names the open view the way the status bar shows it.
func (m *Model) Location() string {
	e := m.side[m.current]
	switch e.kind {
	case entryInbox:
		return "inbox"
	case entryActivity:
		return "activity"
	}
	return "#" + e.path
}

func (e sideEntry) label() string {
	switch e.kind {
	case entryInbox:
		return "Inbox"
	case entryActivity:
		return "Activity"
	}
	return e.path
}

func errorText(err error) string { return fmt.Sprintf("error: %v", err) }
