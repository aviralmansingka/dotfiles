package holotable

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

const ticketsRefresh = time.Minute

func WithTickets(src missions.TrackerTickets) Option { return func(m *Model) { m.tickets.src = src } }

type ticketsState struct {
	src      missions.TrackerTickets
	list     []mission.TrackerTicket
	loaded   bool
	finished bool
	filter   string
	seq      int
	sel      string
	open     string
	off      int
}

type ticketsMsg struct {
	seq  int
	list []mission.TrackerTicket
	err  error
}

type ticketsTickMsg struct{ seq int }

func (m *Model) loadTickets() tea.Cmd {
	if m.tickets.src == nil {
		return nil
	}
	m.tickets.seq++
	ctx, src, seq, finished := m.ctx, m.tickets.src, m.tickets.seq, m.tickets.finished
	return func() tea.Msg {
		list, err := src.TrackerTickets(ctx, finished)
		return ticketsMsg{seq: seq, list: list, err: err}
	}
}

func (m *Model) updateTickets(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case ticketsMsg:
		if v.seq != m.tickets.seq {
			return nil, true
		}
		m.errs[srcTickets] = v.err
		if v.err == nil {
			m.tickets.list, m.tickets.loaded = v.list, true
			m.keepTicket()
		}
		if m.live && m.view.kind == entryTickets {
			return tea.Tick(ticketsRefresh, func(time.Time) tea.Msg { return ticketsTickMsg{v.seq} }), true
		}
		return nil, true
	case ticketsTickMsg:
		if v.seq != m.tickets.seq || m.view.kind != entryTickets {
			return nil, true
		}
		return m.loadTickets(), true
	}
	return nil, false
}

func ticketMatches(t mission.TrackerTicket, filter string) bool {
	text := strings.ToLower(strings.Join(append([]string{t.Repo, t.ID, t.Title, t.State, t.Priority, t.Assignee}, t.Labels...), " "))
	for _, word := range strings.Fields(strings.ToLower(filter)) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

func (m *Model) shownTickets() []mission.TrackerTicket {
	var out []mission.TrackerTicket
	for _, t := range m.tickets.list {
		if ticketMatches(t, m.tickets.filter) {
			out = append(out, t)
		}
	}
	return out
}

func (m *Model) keepTicket() {
	shown := m.shownTickets()
	if i := slices.IndexFunc(shown, func(t mission.TrackerTicket) bool { return t.ID == m.tickets.sel }); i >= 0 {
		m.mainCur = i
	} else {
		m.moveTicketTo(0)
	}
	if _, ok := m.openTicket(); !ok {
		m.tickets.open = ""
	}
}

func (m *Model) moveTicketTo(i int) {
	shown := m.shownTickets()
	m.mainCur, m.tickets.sel = max(0, min(len(shown)-1, i)), ""
	if len(shown) > 0 {
		m.tickets.sel = shown[m.mainCur].ID
	}
}

func (m *Model) openTicket() (mission.TrackerTicket, bool) {
	i := slices.IndexFunc(m.tickets.list, func(t mission.TrackerTicket) bool { return t.ID == m.tickets.open })
	if m.tickets.open == "" || i < 0 {
		return mission.TrackerTicket{}, false
	}
	return m.tickets.list[i], true
}

func (m *Model) selectedTicket() (mission.TrackerTicket, bool) {
	if t, ok := m.openTicket(); ok {
		return t, true
	}
	shown := m.shownTickets()
	if m.mainCur >= len(shown) {
		return mission.TrackerTicket{}, false
	}
	return shown[m.mainCur], true
}

func (m *Model) moveTicket(delta int) {
	if _, ok := m.openTicket(); ok {
		m.tickets.off = max(0, min(len(m.mainContent)-m.mainRows(), m.tickets.off+delta))
		return
	}
	m.moveTicketTo(clampMove(m.mainCur, delta, len(m.shownTickets())))
}

func (m *Model) showTicket() {
	if t, ok := m.selectedTicket(); ok {
		m.tickets.open, m.tickets.off, m.freeMain = t.ID, 0, nil
	}
}

func (m *Model) closeTicket() { m.tickets.open, m.freeMain = "", nil }

func (m *Model) toggleFinishedTickets() tea.Cmd {
	m.tickets.finished, m.tickets.list, m.tickets.loaded = !m.tickets.finished, nil, false
	m.closeTicket()
	m.moveTicketTo(0)
	return m.loadTickets()
}

func (m *Model) filterTickets() tea.Cmd {
	return m.askMission("⌕ ", "words in the ticket; empty shows all", true, func(text string) tea.Cmd {
		m.closeTicket()
		m.tickets.filter = text
		m.moveTicketTo(0)
		return nil
	})
}

func (m *Model) finishedTicketsLabel() string {
	if m.tickets.finished {
		return "Show open"
	}
	return "Show finished"
}

func (m *Model) ticketMenu() (string, []sheetItem) {
	title, items := screenNames[screenTickets], []sheetItem{}
	if t, ok := m.selectedTicket(); ok {
		title = t.ID
		items = append(items, sheetItem{"y", "Copy its link", func() tea.Cmd { return m.clip(t.URL) }})
	}
	return title, append(items, sheetItem{"d", m.finishedTicketsLabel(), m.toggleFinishedTickets}, sheetItem{"/", "Filter…", m.filterTickets})
}

func (m *Model) ticketsSub() string {
	which := "open"
	if m.tickets.finished {
		which = "finished"
	}
	if t, ok := m.openTicket(); ok {
		return t.Repo + " · view only"
	}
	n := len(m.shownTickets())
	sub := fmt.Sprintf("%d %s", n, which)
	if m.tickets.filter != "" {
		sub += fmt.Sprintf(" of %d · ⌕ %s", len(m.tickets.list), m.tickets.filter)
	}
	return sub + " · view only" + m.keyHint(" · d "+strings.ToLower(m.finishedTicketsLabel()))
}

func (m *Model) ticketMark(t mission.TrackerTicket) string {
	switch t.Kind {
	case "started":
		return m.pal.fg(m.pal.stateClaimed).Render("◉")
	case "completed":
		return m.pal.fg(m.pal.muted).Render("✓")
	case "canceled", "duplicate":
		return m.pal.fg(m.pal.muted).Render("✕")
	case "unstarted":
		return m.pal.fg(m.pal.stateReady).Render("○")
	}
	return m.pal.fg(m.pal.faint).Render("◌")
}

func (m *Model) ticketLines(w int) ([]string, []int, int, int) {
	muted := m.pal.fg(m.pal.muted)
	if t, ok := m.openTicket(); ok {
		lines := m.ticketPage(t, w)
		off := max(0, min(len(lines)-m.mainRows(), m.tickets.off))
		return lines, nil, off, off + m.mainRows()
	}
	shown := m.shownTickets()
	if len(shown) == 0 {
		text := "No tickets here."
		switch {
		case !m.tickets.loaded && m.errs[srcTickets] != nil:
			text = "Linear could not be read; trying again in a minute."
		case !m.tickets.loaded:
			text = "Loading…"
		case m.tickets.filter != "":
			text = "No ticket matches. esc clears the filter."
		}
		return []string{fit(" "+muted.Render(text), w)}, nil, 0, 1
	}
	idW := 0
	for _, t := range shown {
		idW = max(idW, lg.Width(t.ID))
	}
	var lines []string
	starts := make([]int, 0, len(shown))
	start, group := 0, ""
	for i, t := range shown {
		if g := t.Repo + "\x00" + t.State; g != group {
			group = g
			if i > 0 {
				lines = append(lines, "")
			}
			n := 0
			for _, o := range shown {
				if o.Repo == t.Repo && o.State == t.State {
					n++
				}
			}
			lines = append(lines, fit(" "+m.ticketMark(t)+" "+m.pal.fg(m.pal.title).Bold(true).Render(t.State)+muted.Render(fmt.Sprintf(" %d · %s", n, t.Repo)), w))
		}
		starts = append(starts, len(lines))
		row := "   " + m.pal.fg(m.pal.link).Render(fit(t.ID, idW)) + "  "
		if t.Mission {
			row += m.pal.fg(m.pal.accent).Render("◆ ")
		}
		row += m.pal.fg(m.pal.text).Render(clean(t.Title))
		var side []string
		if !m.phone() {
			for _, s := range []string{t.Priority, t.Assignee} {
				if s != "" {
					side = append(side, clean(s))
				}
			}
		}
		row = right(row, muted.Render(strings.Join(side, " · "))+" ", w)
		if i == m.mainCur {
			start = len(lines)
			row = paint(row, w, m.pal.selBg)
		}
		lines = append(lines, row)
	}
	top := start
	if m.mainCur == 0 {
		top = 0
	}
	return lines, starts, top, start + 1
}

func (m *Model) ticketPage(t mission.TrackerTicket, w int) []string {
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	in := max(1, w-2)
	var lines []string
	for _, l := range wrapWords(clean(t.Title), in) {
		lines = append(lines, m.pal.fg(m.pal.bright).Bold(true).Render(l))
	}
	facts := []string{t.State, t.Priority, t.Assignee}
	if t.Parent != "" {
		facts = append(facts, "part of "+t.Parent)
	}
	facts = append(append(facts, t.Labels...), "updated "+ago(t.Updated, m.at))
	facts = slices.DeleteFunc(facts, func(s string) bool { return s == "" })
	for i, l := range wrapWords(clean(t.ID+" · "+strings.Join(facts, " · ")), max(1, in-2)) {
		lead := "  "
		if i == 0 {
			lead = m.ticketMark(t) + " "
		}
		lines = append(lines, lead+text.Render(l))
	}
	for _, l := range wrapWords(clean(t.URL), in) {
		lines = append(lines, m.pal.fg(m.pal.link).Render(l))
	}
	lines = append(lines, m.pal.fg(m.pal.line).Render(strings.Repeat("─", in)))
	if strings.TrimSpace(t.Text) == "" {
		lines = append(lines, muted.Render("This ticket has no description."))
	} else {
		body, _ := m.body(bus.Message{Text: t.Text}, in, true)
		lines = append(lines, body...)
	}
	for i, l := range lines {
		lines[i] = fit(" "+l, w)
	}
	return lines
}
