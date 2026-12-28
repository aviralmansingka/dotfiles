package holotable

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

type spot struct {
	channel string
	thread  int64
}

type addresseeMsg struct {
	at  spot
	to  string
	err error
}

func (m *Model) composerSpot(thread bool) spot {
	if thread {
		if h := m.commsMission(); h != "" {
			return spot{channel: "m/" + h}
		}
		root := m.threadRoot()
		if root == 0 {
			return spot{}
		}
		return spot{m.threadChannel(root), root}
	}
	if m.view.kind != entryChannel {
		return spot{}
	}
	return spot{channel: m.view.path}
}

func (m *Model) loadAddressee(thread bool) tea.Cmd {
	at := m.composerSpot(thread)
	if _, mission := bus.MissionSlug(at.channel); !mission {
		return nil
	}
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		to, err := s.Addressee(ctx, actor, at.channel, at.thread)
		return addresseeMsg{at, to, err}
	}
}

func (m *Model) applyAddressee(v addresseeMsg) {
	if v.err == nil {
		m.addressees[v.at] = v.to
	}
}

func (m *Model) addressee(thread bool) string {
	at := m.composerSpot(thread)
	return calledIn(at.channel, m.addressees[at])
}

func calledIn(channel, actor string) string {
	switch name := bus.CrewName(channel, actor); name {
	case "captain", bus.CommanderProfile:
		return "the " + name
	default:
		return name
	}
}

func (m *Model) draftNote(thread bool, text string) string {
	at := m.composerSpot(thread)
	if _, mission := bus.MissionSlug(at.channel); !mission || m.editing != nil || strings.TrimSpace(text) == "" {
		return ""
	}
	tagged, _ := bus.ResolveKnownMentions(at.channel, m.actor, text, m.actors)
	if len(tagged) == 0 {
		if to := m.addressee(thread); to != "" {
			return "to " + to
		}
		return ""
	}
	names := make([]string, len(tagged))
	for i, id := range tagged {
		names[i] = calledIn(at.channel, id)
	}
	return "to " + strings.Join(names, ", ")
}

func (m *Model) notedTopEdge(w int, note string, focused bool) string {
	inner := w - 2
	if inner < 8 {
		return m.edge(w, "╭", "╮", focused)
	}
	note = ansi.Truncate(note, inner-4, "…")
	es := m.pal.fg(m.frameColor(focused))
	return es.Render("╭─ ") + m.pal.fg(m.pal.muted).Render(note) + es.Render(" "+strings.Repeat("─", inner-lg.Width(note)-3)+"╮")
}
