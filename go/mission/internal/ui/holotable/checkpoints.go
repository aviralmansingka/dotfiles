package holotable

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type Checkpoints interface {
	Accept(handle, checkpoint, note, actor string) (string, error)
	SendBack(handle, checkpoint, note, actor string) (string, error)
}

func WithCheckpoints(c Checkpoints) Option { return func(m *Model) { m.checkpoints = c } }

type deciding struct {
	handle, checkpoint string
	accept             bool
}

type checkpointDecidedMsg struct {
	result string
	err    error
}

func checkpointOf(msg bus.Message) (handle, id string, ok bool) {
	if msg.Labels["mission.reason"] != bus.ReasonCheckpoint || msg.DeletedAt != nil {
		return "", "", false
	}
	handle, id = msg.Labels["mission.handle"], msg.Labels["mission.checkpoint"]
	if handle == "" {
		handle = strings.TrimPrefix(msg.Channel, "m/")
	}
	if id == "" {
		rest, found := strings.CutPrefix(msg.Text, "checkpoint-reached: ")
		id, _, _ = strings.Cut(rest, ":")
		if !found {
			id = ""
		}
	}
	return handle, id, handle != msg.Channel && strings.Contains(handle, "/") && id != ""
}

func actingProfile(actor string) string {
	_, profile, _ := strings.Cut(actor, "/")
	return profile
}

func (m *Model) mayDecide(id string, accept bool) bool {
	if m.checkpoints == nil {
		m.flash = "this holotable has no mission ledger to decide " + id
		return false
	}
	action, verb := mission.Action("retry"), "ask for changes on"
	if accept {
		action, verb = "accept", "approve"
	}
	if err := mission.Allow(actingProfile(m.actor), action); err != nil {
		m.flash = fmt.Sprintf("%s may not %s %s; only the %s may", m.actor, verb, id, mission.Who(action))
		return false
	}
	return true
}

func (m *Model) approve(handle, id string) tea.Cmd {
	if !m.mayDecide(id, true) {
		return nil
	}
	return m.decide(deciding{handle: handle, checkpoint: id, accept: true}, "Approved")
}

func (m *Model) startDecide(handle, id string, accept bool) tea.Cmd {
	if !m.mayDecide(id, accept) {
		return nil
	}
	m.mode, m.deciding = ModeLabel, &deciding{handle: handle, checkpoint: id, accept: accept}
	m.filter.Reset()
	if accept {
		m.filter.Prompt = "approve " + id + " "
		m.filter.Placeholder = "note for mission accept, then enter; esc cancels"
	} else {
		m.filter.Prompt = "changes " + id + " "
		m.filter.Placeholder = "what to change; the step starts over with this note"
	}
	return m.filter.Focus()
}

func (m *Model) decideKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "enter":
		d, note := *m.deciding, strings.TrimSpace(m.filter.Value())
		m.deciding = nil
		m.closeLabel()
		if msg.String() == "esc" {
			return nil
		}
		if note == "" {
			m.flash = d.checkpoint + " needs a note; nothing was decided"
			return nil
		}
		return m.decide(d, note)
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	return cmd
}

func (m *Model) decide(d deciding, note string) tea.Cmd {
	m.flash = "deciding " + d.checkpoint + "…"
	c, actor := m.checkpoints, m.actor
	return func() tea.Msg {
		decide := c.SendBack
		if d.accept {
			decide = c.Accept
		}
		result, err := decide(d.handle, d.checkpoint, note, actor)
		return checkpointDecidedMsg{result, err}
	}
}

func (m *Model) applyDecided(v checkpointDecidedMsg) tea.Cmd {
	m.flash = v.result
	if v.err != nil {
		m.flash = v.err.Error()
	}
	return tea.Batch(m.loadItems(true), m.readThread(true), m.loadSidebar(), m.loadMissions())
}
