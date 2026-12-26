package holotable

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type AgentTarget struct {
	Author, Handle, Step string
	FromMessage          bool
}

type AgentResult struct {
	Flash, Copy string
}

type Agents interface {
	Open(t AgentTarget, acting string) (AgentResult, error)
}

func WithAgents(a Agents) Option { return func(m *Model) { m.agents = a } }

type agentOpenedMsg struct {
	AgentResult
	err error
}

func agentTarget(msg bus.Message) (AgentTarget, bool) {
	if _, profile, ok := strings.Cut(msg.Author, "/"); ok {
		if role, e := mission.RoleOf(profile); e == nil && role != mission.RoleGeneral {
			return AgentTarget{Author: msg.Author}, true
		}
	}
	handle, step := msg.Labels["mission.handle"], msg.Labels["mission.step"]
	if handle == "" && step != "" {
		handle = strings.TrimPrefix(msg.Channel, "m/")
	}
	if strings.Count(handle, "/") != 1 {
		return AgentTarget{}, false
	}
	return AgentTarget{Handle: handle, Step: step, FromMessage: true}, true
}

func (t AgentTarget) who() string {
	if t.Author != "" {
		_, profile, _ := strings.Cut(t.Author, "/")
		return profile
	}
	if t.Step != "" {
		return t.Handle + " " + t.Step
	}
	return t.Handle + "'s captain"
}

func (m *Model) startOpenAgent() tea.Cmd {
	msg, ok := m.selectedMsg()
	if !ok {
		m.flash = "select a message first, to open the agent behind it"
		return nil
	}
	if m.agents == nil {
		m.flash = "this holotable has no mission ledger to open agents from"
		return nil
	}
	t, ok := agentTarget(msg)
	if !ok {
		m.flash = "no agent to open: this message is from " + msg.Author
		return nil
	}
	return m.openAgent(t)
}

func (m *Model) startOpenStepAgent() tea.Cmd {
	c, ok := m.openMission()
	if !ok || len(c.Steps) == 0 {
		m.flash = "open a mission and select a step first, to open its agent"
		return nil
	}
	st := c.Steps[m.msn.step]
	if len(st.Attempts) == 0 {
		m.flash = c.Handle + " " + st.ID + " has no agent yet"
		return nil
	}
	return m.openAgent(AgentTarget{Handle: c.Handle, Step: st.ID})
}

func (m *Model) openAgent(t AgentTarget) tea.Cmd {
	if m.agents == nil {
		m.flash = "this holotable has no mission ledger to open agents from"
		return nil
	}
	m.flash = "opening " + t.who() + "…"
	agents, actor := m.agents, m.actor
	return func() tea.Msg {
		r, err := agents.Open(t, actor)
		return agentOpenedMsg{r, err}
	}
}

func (m *Model) applyAgentOpened(v agentOpenedMsg) tea.Cmd {
	if v.err != nil {
		m.flash = "✗ " + v.err.Error()
		return nil
	}
	m.flash = v.Flash
	if v.Copy == "" {
		return nil
	}
	return tea.Raw(ansi.SetSystemClipboard(v.Copy))
}
