package holotable

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

func WithNotes(keeper bus.Memory) Option { return func(m *Model) { m.notes.keeper = keeper } }

type notesState struct {
	keeper bus.Memory
	list   []bus.Note
	err    error
}

type (
	notesMsg struct {
		owner string
		list  []bus.Note
		err   error
	}
	noteGoneMsg struct {
		note bus.Note
		err  error
	}
	noteSourceMsg struct {
		note bus.Note
		msgs []bus.Message
		err  error
	}
)

func notesOf(chat string) view { return view{kind: entryNotes, path: chat} }

func (m *Model) loadNotes() tea.Cmd {
	keeper := m.notes.keeper
	if keeper == nil {
		return nil
	}
	ctx := m.ctx
	owner, _, _ := strings.Cut(m.actor, "/")
	return func() tea.Msg {
		list, err := keeper.Notes(ctx, bus.NoteFilter{Owner: owner})
		return notesMsg{owner, list, err}
	}
}

func (m *Model) updateNotes(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case notesMsg:
		if owner, _, _ := strings.Cut(m.actor, "/"); owner != v.owner {
			return nil, true
		}
		if m.notes.err = v.err; v.err == nil {
			m.notes.list = v.list
		}
		m.showNotes()
	case noteGoneMsg:
		if v.err != nil {
			m.flash = v.err.Error()
			return m.loadNotes(), true
		}
		m.flash = fmt.Sprintf("note %d removed; mission memory history keeps it", v.note.ID)
		m.notes.list = slices.DeleteFunc(slices.Clone(m.notes.list), func(n bus.Note) bool { return n.ID == v.note.ID })
		m.showNotes()
		return m.loadNotes(), true
	case noteSourceMsg:
		return m.openSource(v), true
	default:
		return nil, false
	}
	return nil, true
}

func (m *Model) notesFor(chat string) []bus.Note {
	name := m.commsName(chat)
	var own, everywhere []bus.Note
	for _, n := range m.notes.list {
		switch {
		case n.Everywhere():
			everywhere = append(everywhere, n)
		case n.Covers(name):
			own = append(own, n)
		}
	}
	return append(own, everywhere...)
}

func (m *Model) showNotes() {
	if m.view.kind != entryNotes {
		return
	}
	sel := int64(0)
	if m.mainCur < len(m.items) {
		sel = m.items[m.mainCur].msg.ID
	}
	m.items, m.loading, m.posts = nil, false, nil
	for _, n := range m.notesFor(m.view.path) {
		m.items = append(m.items, item{msg: bus.Message{ID: -n.ID, Author: n.Author, Text: n.Text, CreatedAt: n.CreatedAt}})
	}
	m.mainCur = clampMove(m.mainCur, 0, len(m.items))
	for i, it := range m.items {
		if it.msg.ID == sel {
			m.mainCur = i
		}
	}
}

func (m *Model) selectedNote() (bus.Note, bool) {
	if notes := m.notesFor(m.view.path); m.view.kind == entryNotes && m.mainCur < len(notes) {
		return notes[m.mainCur], true
	}
	return bus.Note{}, false
}

func (m *Model) notesItem() sheetItem {
	chat := m.view.path
	return sheetItem{"n", fmt.Sprintf("What Cody remembers (%d)", len(m.notesFor(chat))), func() tea.Cmd { return m.goView(notesOf(chat)) }}
}

func (m *Model) noteMenu() (string, []sheetItem) {
	n, ok := m.selectedNote()
	if !ok {
		return screenNames[screenNotes], nil
	}
	label := "Remove it from " + n.Project
	if n.Everywhere() {
		label = "Remove it from every project"
	}
	var items []sheetItem
	if n.Source != 0 {
		items = append(items, sheetItem{"o", "Open the message it came from", m.openNote})
	}
	return fmt.Sprintf("Note %d", n.ID), append(items, sheetItem{"x", label, m.removeNote})
}

func (m *Model) removeNote() tea.Cmd {
	n, ok := m.selectedNote()
	if !ok {
		return nil
	}
	ctx, actor, keeper := m.ctx, m.actor, m.notes.keeper
	return func() tea.Msg {
		_, err := keeper.Forget(ctx, bus.ForgetInput{Actor: actor, ID: n.ID})
		return noteGoneMsg{n, err}
	}
}

func (m *Model) openNote() tea.Cmd {
	n, ok := m.selectedNote()
	if !ok {
		return nil
	}
	if n.Source == 0 {
		m.flash = "this note was added with mission memory, not from a message"
		return nil
	}
	ctx, s := m.ctx, m.store
	return func() tea.Msg {
		msgs, err := s.Read(ctx, bus.ReadFilter{After: n.Source - 1, Before: n.Source + 1, Limit: 1})
		return noteSourceMsg{n, msgs, err}
	}
}

func (m *Model) openSource(v noteSourceMsg) tea.Cmd {
	switch {
	case v.err != nil:
		m.flash = v.err.Error()
	case len(v.msgs) == 0:
		m.flash = fmt.Sprintf("message %d is gone", v.note.Source)
	case m.view.kind != entryNotes:
	case isComms(view{entryChannel, v.msgs[0].Channel}) && v.msgs[0].Re == 0:
		m.wantSel, m.wantOpen = v.msgs[0].ID, false
		return m.goView(view{entryChannel, v.msgs[0].Channel})
	default:
		return m.goToMessage(v.msgs[0])
	}
	return nil
}

func (m *Model) notesHint() string {
	if m.phone() {
		return "swipe right for the chat"
	}
	return "esc goes back to the chat"
}

func (m *Model) noteLines(w int) ([]string, []int, int, int) {
	cw, pad := commsCols(w)
	muted, faint := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.faint)
	notes := m.notesFor(m.view.path)
	if len(notes) == 0 {
		text := "Nothing yet. Tell Cody a rule in the chat, such as \"from now on, …\", and he keeps it here."
		if m.notes.err != nil {
			text = "The notes could not be read: " + m.notes.err.Error()
		}
		var lines []string
		for _, l := range wrapWords(text, cw) {
			lines = append(lines, muted.Render(l))
		}
		return indent(append([]string{""}, lines...), pad, w), nil, 0, 1
	}
	var lines []string
	var heads []int
	start, end := 0, 0
	for i, n := range notes {
		if i == 0 || n.Everywhere() != notes[i-1].Everywhere() {
			scope := cmp.Or(n.Project, "Every project")
			if i == 0 {
				lines = append(lines, "")
			}
			lines = append(lines, m.pal.fg(m.pal.accent).Bold(true).Render(scope))
		}
		heads = append(heads, len(lines))
		from := fmt.Sprintf("from message %d", n.Source)
		if n.Source == 0 {
			from = "added by hand"
		}
		var rows []string
		for _, l := range wrapWords(n.Text, max(1, cw-2)) {
			rows = append(rows, " "+m.pal.fg(m.pal.bright).Render(l))
		}
		rows = append(rows, " "+muted.Render(n.Kind+" · "+n.CreatedAt.Local().Format("Jan 2, 2006"))+faint.Render(" · "+from))
		if i == m.mainCur {
			start, end = len(lines), len(lines)+len(rows)
			for j := range rows {
				rows[j] = m.selected(fit(rows[j], cw), cw, m.focus == PaneMain && m.mode == ModeNormal)
			}
		}
		lines = append(append(lines, rows...), "")
	}
	m.mainRowLines = max(1, len(lines)/len(notes))
	return indent(lines, pad, w), heads, start, end
}
