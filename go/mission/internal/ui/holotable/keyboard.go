package holotable

import tea "charm.land/bubbletea/v2"

type Keyboard interface{ Show(on bool) (refused bool) }

type keyboardMsg struct{ refused bool }

func WithKeyboard(k Keyboard) Option { return func(m *Model) { m.keyboard = k } }

func (m *Model) typingText() bool {
	switch {
	case m.viewer != nil || m.actions != nil || m.help:
		return false
	case m.mode == ModeJump:
		return !m.jump.profile || m.jump.typing
	case m.mode != ModeNormal:
		return true
	case m.projForm != nil:
		return !m.projForm.busy && (m.projForm.row == formName || m.projForm.row == formLabel)
	case m.runPick != nil:
		return m.runPick.input != nil
	case m.decisions != nil:
		return m.decisions.typing
	}
	return false
}

func (m *Model) followKeyboard() tea.Cmd {
	on := m.typingText()
	again := on && m.tapped
	m.tapped = false
	if m.keyboard == nil || !m.drawer() || on == m.keyboardOn && !again {
		return nil
	}
	m.keyboardOn = on
	k := m.keyboard
	return func() tea.Msg {
		return keyboardMsg{k.Show(on)}
	}
}
