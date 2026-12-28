package holotable

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type ProjectBook struct {
	Projects []mission.Project
	Repos    []string
	Labels   map[string]mission.Labels
	Status   map[string]string
}

type ProjectSource interface {
	Book(ctx context.Context) (ProjectBook, error)
	Create(ctx context.Context, p mission.Project) error
	TrackerProjects(ctx context.Context) ([]mission.TrackerProject, error)
}

func WithProjects(p ProjectSource) Option { return func(m *Model) { m.projects = p } }

type bookMsg struct {
	book ProjectBook
	err  error
}

type archivedMsg struct {
	paths    []string
	asked    int
	archived bool
	err      error
}

type archiveAsk struct {
	paths []string
	name  string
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
	m.liveStatuses()
	m.clampProjects()
	m.showMade()
	return tea.Batch(m.rebuildSide(), m.saveIfPruned())
}

func (m *Model) liveStatuses() {
	if len(m.msn.cards) > 0 && m.book.Status == nil {
		m.book.Status = map[string]string{}
	}
	for _, c := range m.msn.cards {
		m.book.Status["m/"+c.Handle] = c.Status
	}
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
	paths, name := m.archiveTargets()
	if len(paths) == 0 {
		m.flash = "select a channel in the sidebar or the Projects view to archive it"
		return nil
	}
	var live []string
	for _, p := range paths {
		if ch, _ := m.channel(p); ch.ArchivedAt == nil {
			live = append(live, p)
		}
	}
	if len(live) == 0 {
		return m.setArchived(paths, false)
	}
	m.archiving = &archiveAsk{paths: live, name: name}
	return nil
}

func (m *Model) archiveTargets() (paths []string, name string) {
	if m.focus == PaneMain && m.view.kind == entryProjects {
		if marked := m.markedPaths(); len(marked) > 0 {
			return marked, ""
		}
		if r, ok := m.projRow(); ok && r.path == "" {
			return m.sectionPaths(r.section), r.name
		}
	}
	if path, ok := m.archiveTarget(); ok {
		return []string{path}, ""
	}
	return nil, ""
}

func (m *Model) archiveKey(msg tea.KeyPressMsg) tea.Cmd {
	ask := m.archiving
	m.archiving = nil
	if msg.String() != "y" && msg.String() != "Y" {
		m.flash = channelsNamed(ask.paths) + " kept"
		return nil
	}
	return m.setArchived(ask.paths, true)
}

func channelsNamed(paths []string) string {
	if len(paths) == 1 {
		return "#" + channelName(paths[0])
	}
	return fmt.Sprintf("%d channels", len(paths))
}

func (m *Model) setArchived(paths []string, archived bool) tea.Cmd {
	a, ok := m.store.(bus.Archiver)
	if !ok {
		m.flash = "this bus cannot archive channels"
		return nil
	}
	ctx, actor := m.ctx, m.actor
	return func() tea.Msg {
		out := archivedMsg{archived: archived, asked: len(paths)}
		for _, path := range paths {
			if out.err = a.ArchiveChannel(ctx, actor, path, archived); out.err != nil {
				break
			}
			out.paths = append(out.paths, path)
		}
		return out
	}
}

func (m *Model) applyArchived(v archivedMsg) tea.Cmd {
	for i := range m.channels {
		if !slices.Contains(v.paths, m.channels[i].Path) {
			continue
		}
		delete(m.projMarks, m.channels[i].Path)
		if v.archived {
			at := m.at
			m.channels[i].ArchivedAt, m.channels[i].ArchivedBy = &at, m.actor
		} else {
			m.channels[i].ArchivedAt, m.channels[i].ArchivedBy = nil, ""
		}
	}
	did, failed := "restored ", "restore"
	if v.archived {
		did, failed = "archived ", "archive"
	}
	switch {
	case v.err != nil && len(v.paths) > 0:
		m.flash = fmt.Sprintf("%s%d of %d, then: %s", did, len(v.paths), v.asked, v.err)
	case v.err != nil:
		m.flash = failed + " failed: " + v.err.Error()
	case v.archived:
		m.flash = did + channelsNamed(v.paths) + " · . shows archived, A restores"
	default:
		m.flash = did + channelsNamed(v.paths)
	}
	m.clampProjects()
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
	case mission.StatusParked:
		return parkedIcon
	case mission.StatusMerging:
		return mergingIcon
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
	case mission.StatusRunning, mission.StatusRetrying, mission.StatusMerging, mission.StatusSucceeded:
		return m.pal.fg(m.pal.accent)
	case mission.StatusWaiting:
		return m.pal.fg(m.pal.decision)
	case mission.StatusParked:
		return m.pal.fg(m.pal.muted)
	case mission.StatusFailed:
		return m.pal.fg(m.pal.alert)
	}
	return m.pal.fg(m.pal.muted)
}

func (m *Model) archiveBox() string {
	ask := m.archiving
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	title := "Archive " + channelsNamed(ask.paths)
	if ask.name != "" {
		title += " of " + ask.name
	}
	body := []string{m.pal.fg(m.pal.title).Bold(true).Render(title + "?"), ""}
	shown := ask.paths
	if room := max(1, m.height-16); len(shown) > room {
		shown = shown[:room]
	}
	running := 0
	for _, path := range ask.paths {
		if s := m.book.Status[path]; s != "" && !mission.MissionStatus(s).Finished() {
			running++
		}
	}
	for _, path := range shown {
		status := m.book.Status[path]
		if len(ask.paths) == 1 {
			where := "Channels"
			if sec := m.sectionOf(path); sec != channelsSection {
				where = strings.TrimPrefix(strings.TrimPrefix(sec, "p/"), "m/")
			}
			body = append(body, m.pal.fg(m.pal.link).Render(where)+muted.Render(" · "+path))
			if status != "" {
				body = append(body, m.statusColor(status).Render(missionStatusGlyph(status)+" ")+text.Render("mission "+status))
			}
			continue
		}
		line := text.Render("# " + channelName(path))
		if status != "" {
			line += "  " + m.statusColor(status).Render(missionStatusGlyph(status)+" ") + muted.Render(status)
		}
		body = append(body, line)
	}
	if more := len(ask.paths) - len(shown); more > 0 {
		body = append(body, muted.Render(fmt.Sprintf("and %d more", more)))
	}
	body = append(body, "",
		muted.Render("• ")+text.Render("hidden from the sidebar and the Projects view"),
		muted.Render("• ")+text.Render("history is kept and stays searchable"),
		muted.Render("• ")+text.Render("space . shows archived channels; space A restores one"))
	switch {
	case running > 0 && len(ask.paths) == 1:
		body = append(body, "", m.pal.fg(m.pal.warn).Render("! the mission is "+m.book.Status[ask.paths[0]]+"; archiving does not stop it"))
	case running > 0:
		body = append(body, "", m.pal.fg(m.pal.warn).Render(fmt.Sprintf("! %s not finished; archiving stops nothing", plural(running, "mission is", "missions are"))))
	}
	body = append(body, "", m.tag(m.pal.warn, m.pal.pillText, true, " y ")+text.Render(" archive   ")+
		m.tag(m.pal.solid, m.pal.insert, true, " any key ")+text.Render(" keep "+map[bool]string{true: "it", false: "them"}[len(ask.paths) == 1]))
	return m.dialog(body)
}

func (m *Model) dialog(body []string) string {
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
