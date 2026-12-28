package holotable

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

type editing struct {
	id, revision int64
	key          string
	thread       bool
	stash        string
}

type (
	changedMsg   struct{ err error }
	editSavedMsg struct {
		id  int64
		err error
	}
)

var (
	keyConfirm = key.NewBinding(key.WithKeys("y", "Y"))
)

func (m *Model) ownSelected(verb string) (bus.Message, bool) {
	msg, ok := m.selectedMsg()
	switch {
	case !ok:
		m.flash = "select a message to " + verb
	case msg.DeletedAt != nil:
		m.flash = "that message is deleted"
	case msg.Author != m.actor:
		m.flash = fmt.Sprintf("only %s can %s that message; you can %s your own", msg.Author, verb, verb)
	default:
		return msg, true
	}
	return bus.Message{}, false
}

func (m *Model) startEdit() tea.Cmd {
	msg, ok := m.ownSelected("edit")
	if !ok {
		return nil
	}
	thread := m.focus == PaneThread && m.threadOpen
	if !thread && m.mainDraftKey() == "" {
		m.flash = "open its channel or thread to edit it"
		return nil
	}
	cmd := m.startWriting(thread)
	ta, name := m.writing()
	m.editing = &editing{id: msg.ID, revision: msg.Revision, key: name, thread: thread, stash: ta.Value()}
	ta.SetValue(msg.Text)
	return cmd
}

func (m *Model) editPane() *textarea.Model {
	if m.editing.thread {
		return &m.reply
	}
	return &m.composer
}

func (m *Model) cancelEdit() {
	if m.editing == nil {
		return
	}
	m.editPane().SetValue(m.editing.stash)
	m.editing = nil
}

func (m *Model) keepEdit() {
	if e := m.editing; e != nil {
		want := m.mainDraftKey()
		if e.thread {
			want = m.threadDraftKey()
		}
		if want != e.key {
			m.cancelEdit()
		}
	}
}

func (m *Model) saveEdit() tea.Cmd {
	e := m.editing
	text := strings.TrimRight(m.editPane().Value(), " \t\n")
	if strings.TrimSpace(text) == "" {
		m.flash = "an edit needs text; D deletes the message"
		return nil
	}
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		_, err := s.Edit(ctx, actor, e.id, text, e.revision)
		return editSavedMsg{id: e.id, err: err}
	}
}

func (m *Model) applyEditSaved(v editSavedMsg) tea.Cmd {
	if v.err != nil {
		m.flash = "not saved: " + v.err.Error()
		return nil
	}
	if m.editing != nil && m.editing.id == v.id {
		m.stopWriting()
	}
	m.flash = fmt.Sprintf("message %d edited", v.id)
	return tea.Batch(m.loadItems(true), m.readThread(true))
}

func (m *Model) startDelete() {
	msg, ok := m.ownSelected("delete")
	if !ok {
		return
	}
	if m.drawer() {
		m.choose(fmt.Sprintf("Delete message %d?", msg.ID),
			sheetItem{"y", "Delete it", func() tea.Cmd { return m.deleteMessage(msg.ID) }},
			sheetItem{"n", "Keep it", func() tea.Cmd { return nil }})
		m.actions.sel = 1
		return
	}
	m.confirmDel = msg.ID
	m.flash = fmt.Sprintf("delete message %d? y/n", msg.ID)
}

func (m *Model) confirmKey(msg tea.KeyPressMsg) tea.Cmd {
	id := m.confirmDel
	m.confirmDel = 0
	if !key.Matches(msg, keyConfirm) {
		m.flash = fmt.Sprintf("message %d kept", id)
		return nil
	}
	return m.deleteMessage(id)
}

func (m *Model) deleteMessage(id int64) tea.Cmd {
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		_, err := s.Delete(ctx, actor, id)
		return changedMsg{err}
	}
}

var reactionPill = regexp.MustCompile(`[` + pillCapLeft + tagEndLeft + `](\S+) \d+[` + pillCapRight + tagEndRight + `]`)

func (m *Model) pillReaction(msg bus.Message, line string, col int) (string, bool) {
	s := ansi.Strip(line)
	if strings.TrimSpace(reactionPill.ReplaceAllString(s, "")) != "" {
		return "", false
	}
	for _, loc := range reactionPill.FindAllStringSubmatchIndex(s, -1) {
		x0, x1 := ansi.StringWidth(s[:loc[0]]), ansi.StringWidth(s[:loc[1]])
		if col < x0 || col >= x1 {
			continue
		}
		glyph := s[loc[2]:loc[3]]
		for name := range msg.Reactions {
			if bus.EmojiGlyph(name) == glyph {
				return name, true
			}
		}
	}
	return "", false
}

func (m *Model) clickReaction(lines []string, msg bus.Message, line, col int) tea.Cmd {
	if line < 0 || line >= len(lines) || msg.DeletedAt != nil {
		return nil
	}
	name, ok := m.pillReaction(msg, lines[line], col)
	if !ok {
		return nil
	}
	return m.react(msg.ID, name, slices.Contains(msg.Reactions[name], m.actor))()
}
