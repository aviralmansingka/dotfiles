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

type reactPick struct {
	id  int64
	sel int
}

type (
	changedMsg   struct{ err error }
	editSavedMsg struct {
		id  int64
		err error
	}
)

var (
	keyPickLeft  = key.NewBinding(key.WithKeys("left", "h"))
	keyPickRight = key.NewBinding(key.WithKeys("right", "l"))
	keyPickEnter = key.NewBinding(key.WithKeys("enter"))
	keyConfirm   = key.NewBinding(key.WithKeys("y", "Y"))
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
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		_, err := s.Delete(ctx, actor, id)
		return changedMsg{err}
	}
}

func (m *Model) startReact() {
	msg, ok := m.selectedMsg()
	if !ok || m.view.kind == entryTasks {
		m.flash = "select a message to react to"
		return
	}
	if msg.DeletedAt != nil {
		m.flash = "that message is deleted"
		return
	}
	m.reacting = &reactPick{id: msg.ID}
}

func (m *Model) reactKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.reacting
	switch {
	case key.Matches(msg, keyPickLeft):
		p.sel = (p.sel + len(reactNames) - 1) % len(reactNames)
		return nil
	case key.Matches(msg, keyPickRight):
		p.sel = (p.sel + 1) % len(reactNames)
		return nil
	}
	m.reacting = nil
	sel := -1
	if i := int(msg.Code - '1'); msg.Mod == 0 && i >= 0 && i < len(reactNames) {
		sel = i
	} else if key.Matches(msg, keyPickEnter) {
		sel = p.sel
	}
	if sel < 0 {
		return nil
	}
	return m.toggleReaction(p.id, reactNames[sel])
}

func (m *Model) toggleReaction(id int64, name string) tea.Cmd {
	for _, msg := range m.thread {
		if msg.ID == id {
			return m.react(id, name, slices.Contains(msg.Reactions[name], m.actor))()
		}
	}
	for _, it := range m.items {
		if it.msg.ID == id {
			return m.react(id, name, slices.Contains(it.msg.Reactions[name], m.actor))()
		}
	}
	return m.react(id, name, false)()
}

func (m *Model) reactPicker() string {
	mu, sel := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.pillText).Background(m.pal.accent).Bold(true)
	parts := []string{mu.Render("react:")}
	for i, name := range reactNames {
		cell := fmt.Sprintf("%d %s", i+1, bus.EmojiGlyph(name))
		if i == m.reacting.sel {
			parts = append(parts, sel.Render(" "+cell+" "))
		} else {
			parts = append(parts, " "+m.pal.fg(m.pal.text).Render(cell)+" ")
		}
	}
	return strings.Join(parts, "") + mu.Render("  ←/→ enter · esc")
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
