package holotable

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type ProjectBook struct {
	Projects []mission.Project
	Labels   map[string]mission.Labels
	Status   map[string]string
}

type ProjectSource interface {
	Book(ctx context.Context) (ProjectBook, error)
}

func WithProjects(p ProjectSource) Option { return func(m *Model) { m.projects = p } }

type bookMsg struct {
	book ProjectBook
	err  error
}

type archivedMsg struct {
	path     string
	archived bool
	err      error
}

type archiveAsk struct {
	path   string
	status string
}

func (m *Model) loadBook() tea.Cmd {
	if m.projects == nil {
		return nil
	}
	m.bookSeen = map[string]bool{}
	for _, ch := range m.channels {
		m.bookSeen[ch.Path] = true
	}
	ctx, src := m.ctx, m.projects
	return func() tea.Msg {
		b, err := src.Book(ctx)
		return bookMsg{book: b, err: err}
	}
}

func (m *Model) bookStale() bool {
	if m.projects == nil {
		return false
	}
	for _, ch := range m.channels {
		if _, _, ok := missionParts(ch.Path); ok && !m.bookSeen[ch.Path] {
			return true
		}
	}
	return false
}

func (m *Model) applyBook(v bookMsg) tea.Cmd {
	m.errs[srcProjects] = v.err
	if v.err != nil {
		return nil
	}
	m.book = v.book
	m.clampProjects()
	return tea.Batch(m.rebuildSide(), m.saveIfPruned())
}

func (m *Model) channel(path string) (bus.Channel, bool) {
	for _, ch := range m.channels {
		if ch.Path == path {
			return ch, true
		}
	}
	return bus.Channel{}, false
}

func (m *Model) archiveTarget() (string, bool) {
	switch {
	case m.focus == PaneSidebar && m.sideCur < len(m.side) && m.side[m.sideCur].kind == entryChannel:
		return m.side[m.sideCur].path, true
	case m.focus == PaneMain && m.view.kind == entryProjects:
		if r, ok := m.projRow(); ok && r.path != "" {
			return r.path, true
		}
	}
	return "", false
}

func (m *Model) startArchive() tea.Cmd {
	path, ok := m.archiveTarget()
	if !ok {
		m.flash = "select a channel in the sidebar or the Projects view to archive it"
		return nil
	}
	ch, _ := m.channel(path)
	if ch.ArchivedAt != nil {
		return m.setArchived(path, false)
	}
	m.archiving = &archiveAsk{path: path, status: m.book.Status[path]}
	return nil
}

func (m *Model) archiveKey(msg tea.KeyPressMsg) tea.Cmd {
	ask := m.archiving
	m.archiving = nil
	if msg.String() != "y" && msg.String() != "Y" {
		m.flash = "#" + channelName(ask.path) + " kept"
		return nil
	}
	return m.setArchived(ask.path, true)
}

func (m *Model) setArchived(path string, archived bool) tea.Cmd {
	a, ok := m.store.(bus.Archiver)
	if !ok {
		m.flash = "this bus cannot archive channels"
		return nil
	}
	ctx, actor := m.ctx, m.actor
	return func() tea.Msg {
		return archivedMsg{path: path, archived: archived, err: a.ArchiveChannel(ctx, actor, path, archived)}
	}
}

func (m *Model) applyArchived(v archivedMsg) tea.Cmd {
	if v.err != nil {
		m.flash = "archive failed: " + v.err.Error()
		return nil
	}
	for i := range m.channels {
		if m.channels[i].Path == v.path {
			if v.archived {
				at := m.at
				m.channels[i].ArchivedAt, m.channels[i].ArchivedBy = &at, m.actor
			} else {
				m.channels[i].ArchivedAt, m.channels[i].ArchivedBy = nil, ""
			}
		}
	}
	if v.archived {
		m.flash = "archived #" + channelName(v.path) + " · . shows archived, A restores"
	} else {
		m.flash = "restored #" + channelName(v.path)
	}
	return tea.Batch(m.rebuildSide(), m.loadSidebar())
}

func (m *Model) toggleArchived() tea.Cmd {
	m.showArchived = !m.showArchived
	if m.showArchived {
		m.flash = "archived channels shown · . hides them"
	} else {
		m.flash = "archived channels hidden"
	}
	m.clampProjects()
	return m.rebuildSide()
}

func missionStatusGlyph(status string) string {
	switch mission.MissionStatus(status) {
	case mission.StatusRunning, mission.StatusRetrying:
		return "●"
	case mission.StatusWaiting:
		return "◆"
	case mission.StatusSucceeded:
		return "✓"
	case mission.StatusFailed, mission.StatusCanceled:
		return "✕"
	case mission.StatusStopped:
		return "‖"
	}
	return ""
}

func (m *Model) statusColor(status string) lg.Style {
	switch mission.MissionStatus(status) {
	case mission.StatusRunning, mission.StatusRetrying, mission.StatusSucceeded:
		return m.pal.fg(m.pal.accent)
	case mission.StatusWaiting:
		return m.pal.fg(m.pal.decision)
	case mission.StatusFailed:
		return m.pal.fg(m.pal.alert)
	}
	return m.pal.fg(m.pal.muted)
}

func (m *Model) archiveBox() string {
	ask := m.archiving
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	where := "Channels"
	if sec := m.sectionOf(ask.path); sec != channelsSection {
		where = strings.TrimPrefix(strings.TrimPrefix(sec, "p/"), "m/")
	}
	body := []string{m.pal.fg(m.pal.title).Bold(true).Render("Archive #" + channelName(ask.path) + "?"), "",
		m.pal.fg(m.pal.link).Render(where) + muted.Render(" · "+ask.path)}
	if ask.status != "" {
		body = append(body, m.statusColor(ask.status).Render(missionStatusGlyph(ask.status)+" ")+text.Render("mission "+ask.status))
	}
	body = append(body, "",
		muted.Render("• ")+text.Render("hidden from the sidebar and the Projects view"),
		muted.Render("• ")+text.Render("its history is kept and stays searchable"),
		muted.Render("• ")+text.Render(". shows archived channels; A on one restores it"))
	if s := mission.MissionStatus(ask.status); ask.status != "" && !s.Finished() {
		body = append(body, "", m.pal.fg(m.pal.warn).Render("! the mission is "+ask.status+"; archiving does not stop it"))
	}
	body = append(body, "", m.tag(m.pal.warn, m.pal.pillText, true, " y ")+text.Render(" archive   ")+
		m.tag(m.pal.solid, m.pal.insert, true, " any key ")+text.Render(" keep it"))
	w := 0
	for _, l := range body {
		w = max(w, lg.Width(l))
	}
	w = min(m.width-2, w+4)
	return m.box(w, len(body)+2, "", strings.Join(body, "\n"), true)
}

func archivedLabel(ch sectionChannel) string {
	return fmt.Sprintf("◌ %s", ch.Name)
}

type DemoProjects struct{}

func (DemoProjects) Book(context.Context) (ProjectBook, error) {
	missions := mission.Labels{"project": "missions"}
	return ProjectBook{
		Projects: []mission.Project{{Name: "Missions", Repo: "dotfiles", Label: "project:missions"}, {Name: "dotfiles", Repo: "dotfiles"}},
		Labels:   map[string]mission.Labels{"m/dotfiles/bus-store": missions, "m/dotfiles/holotable-comms": missions},
		Status:   map[string]string{"m/dotfiles/bus-store": string(mission.StatusRunning), "m/dotfiles/holotable-comms": string(mission.StatusSucceeded)},
	}, nil
}
