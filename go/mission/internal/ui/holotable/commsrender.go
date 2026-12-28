package holotable

import (
	"cmp"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func commsCols(w int) (chat, pad int) {
	chat = max(1, min(commsChatW, w-2))
	return chat, max(0, (w-chat)/2)
}

func indent(lines []string, pad, w int) []string {
	for i := range lines {
		lines[i] = fit(strings.Repeat(" ", pad)+lines[i], w)
	}
	return lines
}

func cardState(c MissionCard) string {
	switch s := mission.MissionStatus(c.Status); {
	case s == mission.StatusSucceeded:
		return "finished"
	case s.Finished() || s == mission.StatusFailed:
		return c.Status
	case c.Lane == LaneCall:
		return "your call"
	}
	return c.Status
}

func (m *Model) cardInk(c MissionCard) color.Color {
	if c.Lane == LaneCall {
		return m.pal.stateBlocked
	}
	return m.statusColor(c.Status).GetForeground()
}

func (m *Model) cardMark(c MissionCard) string {
	if c.Lane == LaneCall && mission.MissionStatus(c.Status) != mission.StatusFailed {
		return m.pal.fg(m.pal.stateBlocked).Render("◆")
	}
	if g := missionStatusGlyph(c.Status); g != "" {
		return m.pal.fg(m.cardInk(c)).Render(g)
	}
	return m.pal.fg(m.pal.stateReady).Render("○")
}

func cardNews(c MissionCard) (line string, at time.Time) {
	switch mission.MissionStatus(c.Status) {
	case mission.StatusParked:
		return withNextCheck(parkedNotice(c), c.NextCheck), at
	case mission.StatusMerging:
		return withNextCheck(strings.TrimSuffix(cmp.Or(c.Merging, "waits for the merge")+" · "+pullName(c.PullURL), " · "), c.NextCheck), at
	case mission.StatusReady:
		return "ready to start", at
	case mission.StatusStopped:
		return "stopped", at
	case mission.StatusSucceeded:
		return "all " + plural(len(c.Steps), "step", "steps") + " done", at
	}
	if len(c.Steps) == 0 {
		return c.Goal, at
	}
	var live []string
	for _, s := range c.Steps {
		if n := len(s.Attempts); s.Live && n > 0 && s.Attempts[n-1].Started.After(at) {
			at = s.Attempts[n-1].Started
		}
		if s.Live {
			live = append(live, s.ID+" "+s.Title)
		}
	}
	if len(live) > 0 {
		return strings.Join(live, " · "), at
	}
	s := c.Steps[focusStep(c)]
	return s.ID + " " + s.Title, at
}

func (m *Model) ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	switch d := m.at.Sub(t); {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func (m *Model) stepBar(c MissionCard, w int) string {
	if len(c.Steps) == 0 {
		return ""
	}
	if len(c.Steps)*3+6 > w {
		return m.progressBar(c, w)
	}
	done := 0
	var b strings.Builder
	for _, s := range c.Steps {
		ink := m.pal.fg(m.pal.frame)
		switch {
		case s.Live:
			ink = m.pal.fg(m.pal.stateClaimed)
		case s.Status == "passed":
			ink, done = m.pal.fg(m.pal.accent), done+1
		case s.Status == "failed":
			ink = m.pal.fg(m.pal.alert)
		case s.Status == "needs_changes":
			ink = m.pal.fg(m.pal.stateBlocked)
		}
		b.WriteString(ink.Render("━━") + " ")
	}
	return b.String() + m.pal.fg(m.pal.muted).Render(fmt.Sprintf("%d/%d", done, len(c.Steps)))
}

func (m *Model) commsBox(title, state string, body []string, w int, edge color.Color) []string {
	es := m.pal.fg(edge)
	room := w - lg.Width(state) - 8
	title = ansi.Truncate(title, max(1, room), "…")
	fill := max(0, w-lg.Width(title)-lg.Width(state)-8)
	out := []string{es.Render("╭─ ") + title + es.Render(" "+strings.Repeat("─", fill)+" ") + state + es.Render(" ─╮")}
	for _, l := range body {
		out = append(out, es.Render("│ ")+fit(l, w-4)+es.Render(" │"))
	}
	return append(out, es.Render("╰"+strings.Repeat("─", max(0, w-2))+"╯"))
}

type commsBody struct {
	lines []string
	spots map[int]commsSpot
}

func (b *commsBody) option(m *Model, n int, label, detail string, star bool, s commsSpot, w int) {
	if m.phone() && m.touchRows() == 2 {
		b.spots[len(b.lines)] = s
		b.lines = append(b.lines, "")
	}
	lead := m.pal.fg(m.pal.stateBlocked).Bold(true).Render(fmt.Sprintf(" %d ", n))
	text := label
	if star {
		text += " ★"
	}
	for i, l := range wrapWords(text, max(1, w-3)) {
		if i > 0 {
			lead = "   "
		}
		b.spots[len(b.lines)] = s
		b.lines = append(b.lines, lead+m.pal.fg(m.pal.bright).Render(l))
	}
	if detail == "" {
		return
	}
	for _, l := range wrapWords(detail, max(1, w-3)) {
		b.spots[len(b.lines)] = s
		b.lines = append(b.lines, "   "+m.pal.fg(m.pal.muted).Render(l))
	}
}

func (m *Model) question(text string, w int) []string {
	var out []string
	for _, l := range wrapWords(text, w) {
		out = append(out, m.pal.fg(m.pal.bright).Bold(true).Render(l))
	}
	return out
}

func (m *Model) askBody(d decisionItem, w int) commsBody {
	b := commsBody{lines: m.question(d.question, w), spots: map[int]commsSpot{}}
	for i, o := range d.opts {
		b.option(m, i+1, o.Label, o.Detail, o.Recommended, commsSpot{d.handle, d.q.ID, i + 1}, w)
	}
	if len(d.opts) == 0 {
		b.option(m, 1, "Write an answer", "", false, commsSpot{d.handle, d.q.ID, 0}, w)
	}
	return b
}

func (m *Model) gateBody(c MissionCard, g MissionGate, w int) commsBody {
	b := commsBody{lines: m.question(g.ID+" "+g.Question, w), spots: map[int]commsSpot{}}
	b.option(m, 1, "Approve", "", false, commsSpot{c.Handle, 0, 1}, w)
	b.option(m, 2, "Ask for changes", "", false, commsSpot{c.Handle, 0, 2}, w)
	return b
}

func (m *Model) waitingBody(c MissionCard, w int) (commsBody, bool) {
	if asks := m.asksOf(c.Handle); len(asks) > 0 {
		return m.askBody(asks[0], w), true
	}
	if g, ok := pendingGate(c); ok {
		return m.gateBody(c, g, w), true
	}
	return commsBody{}, false
}

func (m *Model) askLines(it item, w int, edge color.Color) ([]string, map[int]commsSpot) {
	c, _ := m.missionCardOf(it.card)
	title := m.pal.fg(m.pal.bright).Bold(true).Render(c.Title)
	if s := it.msg.Labels["step"]; s != "" {
		title += m.pal.fg(m.pal.muted).Render(" · " + s)
	}
	d, ok := m.askByID(it.msg.ID)
	if !ok {
		d = pairDecisions([]bus.Message{it.msg}, nil)[0]
	}
	if d.pending() && !m.comms.sending[d.q.ID] {
		b := m.askBody(d, w-4)
		return m.commsBox(m.pal.fg(m.pal.stateBlocked).Render("◆ ")+title, m.pal.fg(m.pal.stateBlocked).Render("your call"), b.lines, w, edge), b.spots
	}
	body := m.question(d.question, w-4)
	answer := "sending…"
	if d.answer != nil {
		answer = strings.Join(strings.Fields(d.answer.Text), " ")
		if who := shortName(d.answer.Author); d.answer.Author != m.actor {
			answer += " · " + who
		}
	}
	for i, l := range wrapWords(answer, max(1, w-6)) {
		lead := "  "
		if i == 0 {
			lead = m.pal.fg(m.pal.accent).Render("✓ ")
		}
		body = append(body, lead+m.pal.fg(m.pal.text).Render(l))
	}
	return m.commsBox(m.pal.fg(m.pal.accent).Render("✓ ")+title, m.pal.fg(m.pal.muted).Render("answered"), body, w, edge), nil
}

func (m *Model) cardLinesOf(it item, newest, selected bool, w int) ([]string, map[int]commsSpot) {
	edge := m.pal.frame
	if selected {
		edge = m.pal.frameFocus
	}
	c, _ := m.missionCardOf(it.card)
	if !it.stub {
		if d, ok := m.askByID(it.msg.ID); !selected && (!ok || d.pending()) {
			edge = m.pal.stateBlocked
		}
		return m.askLines(it, w, edge)
	}
	mark, state := m.cardMark(c), m.pal.fg(m.cardInk(c)).Render(cardState(c))
	if !newest {
		line := right(m.pal.fg(m.pal.faint).Render("└ ")+mark+" "+m.pal.fg(m.pal.muted).Render(ansi.Truncate(c.Title, max(1, w-lg.Width(state)-6), "…")), state, w)
		if selected {
			line = m.selected(line, w, true)
		}
		return []string{line}, nil
	}
	b, waiting := m.waitingBody(c, w-4)
	if waiting {
		if !selected {
			edge = m.pal.stateBlocked
		}
		state = m.pal.fg(m.pal.stateBlocked).Render("your call")
		mark = m.pal.fg(m.pal.stateBlocked).Render("◆")
	} else {
		news, at := cardNews(c)
		ago := m.pal.fg(m.pal.faint).Render(m.ago(at))
		b.lines = []string{right(m.pal.fg(m.pal.text).Render(ansi.Truncate(news, max(1, w-4-lg.Width(ago)-1), "…")), ago, w-4)}
		if bar := m.stepBar(c, w-4); bar != "" {
			b.lines = append(b.lines, bar)
		}
	}
	return m.commsBox(mark+" "+m.pal.fg(m.pal.bright).Bold(true).Render(c.Title), state, b.lines, w, edge), b.spots
}

func (m *Model) chatMessage(msg bus.Message, w int, l look) []string {
	faint := m.pal.fg(m.pal.faint)
	extras := func(textW int) []string {
		out := m.attachmentRows(m.chipFiles(msg), textW)
		out = append(out, m.imageRows(msg, textW)...)
		out = append(out, m.unfurlRows(msg, textW)...)
		return append(out, m.reactionRows(msg, textW)...)
	}
	var out []string
	if !bus.IsAgent(msg.Author) {
		body := m.revisionMarks(msg, m.collapse(msg, max(1, min(w-6, w*3/4)), l), w)
		bw := 0
		for _, t := range body {
			bw = max(bw, lg.Width(strings.TrimRight(ansi.Strip(t), " ")))
		}
		bw += 4
		if !l.grouped {
			head := hhmm(msg.CreatedAt)
			if msg.Author != m.actor {
				head = m.who(msg.Author) + "  " + head
			}
			out = append(out, right("", faint.Render(head), w))
		}
		for _, t := range body {
			out = append(out, right("", paint("  "+t, bw, m.pal.solid), w))
		}
		for _, t := range extras(w) {
			out = append(out, fit(t, w))
		}
		if l.mark != "" {
			out = append(out, right("", l.mark, w))
		}
		return append(out, l.summaryLines(w)...)
	}
	if !l.grouped {
		_, role, _, _ := RoleBadge(msg.Author)
		out = append(out, m.pal.fg(m.roleColor(msg.Author, role)).Bold(true).Render(chatName(msg.Author))+"  "+faint.Render(hhmm(msg.CreatedAt)))
	}
	if l.quote != "" {
		out = append(out, l.quote)
	}
	out = append(out, m.revisionMarks(msg, m.collapse(msg, w, l), w)...)
	out = append(out, extras(w)...)
	out = append(out, l.summaryLines(w)...)
	for i := range out {
		out[i] = fit(out[i], w)
	}
	return out
}

func chatName(actor string) string {
	name := shortName(actor)
	if bus.IsCommander(actor) || strings.HasPrefix(name, bus.CommanderProfile+"-") {
		return "Cody"
	}
	return name
}

func (l look) summaryLines(w int) []string {
	if l.summary == "" {
		return nil
	}
	return []string{fit(l.summary, w)}
}

func (m *Model) commsLines(w int) ([]string, []int, int, int) {
	cw, pad := commsCols(w)
	m.comms.spots = map[int]commsSpot{}
	sending, marks := m.outgoingRows(m.mainKey)
	items := slices.Clip(m.items)
	for _, msg := range sending {
		items = append(items, item{msg: msg})
	}
	if len(items) == 0 {
		hello := []string{"", m.pal.fg(m.pal.bright).Bold(true).Render("Ask Cody for anything in " + m.commsName(m.view.path) + "."),
			m.pal.fg(m.pal.muted).Render("Missions show up here as cards, with the questions that wait on you.")}
		var lines []string
		for _, l := range hello {
			lines = append(lines, strings.Split(ansi.Wordwrap(l, cw, ""), "\n")...)
		}
		return indent(lines, pad, w), nil, 0, 1
	}
	newest, asked := map[string]int{}, map[int64]bool{}
	for i, it := range items {
		if d, ok := m.askByID(it.msg.ID); ok && d.pending() {
			asked[it.msg.ID] = true
		}
		if it.card != "" {
			newest[it.card] = i
		}
	}
	focused := m.focus == PaneMain && m.mode == ModeNormal
	var lines []string
	edge := strings.Repeat(" ", max(0, pad-1))
	add := func(bar string, rows ...string) {
		for _, r := range rows {
			lines = append(lines, fit(edge+bar+r, w))
		}
	}
	heads := make([]int, 0, len(m.items))
	start, end := 0, 0
	newShown := false
	var prev *bus.Message
	for i, it := range items {
		span := len(lines)
		fresh := prev == nil
		if prev == nil || !sameDay(prev.CreatedAt, it.msg.CreatedAt) {
			if prev != nil {
				add(" ", "")
			}
			add(" ", m.dayRule(it.msg.CreatedAt, cw))
			fresh = true
		}
		if !it.stub && !newShown && m.newFrom != 0 && it.msg.ID >= m.newFrom && it.msg.Author != m.actor {
			add(" ", m.newRule(cw))
			newShown, fresh = true, true
		}
		grouped := !it.stub && it.card == "" && !fresh && items[i-1].card == "" && items[i-1].replies == 0 && prev.Author == it.msg.Author &&
			it.msg.CreatedAt.Sub(prev.CreatedAt) < groupWindow && !it.msg.CreatedAt.Before(prev.CreatedAt)
		if !it.stub && !grouped {
			add(" ", "")
		}
		landed := i < len(m.items)
		selected := landed && i == m.mainCur
		bar := " "
		var rows []string
		var spots map[int]commsSpot
		_, revealing := m.motion.reveals[it.msg.ID]
		switch {
		case it.stub && revealing:
		case it.card != "":
			rows, spots = m.cardLinesOf(it, newest[it.card] == i && !reportsAsk(it, asked), selected && focused, cw)
		default:
			l := look{grouped: grouped, selected: selected, chat: true, summary: m.summary(it, m.newReplies(it), cw), quote: m.quoteOf(it, cw)}
			if !landed {
				l.mark = marks[i-len(m.items)]
			}
			rows = m.cachedMessage(it.msg, cw, l)
			if selected && focused && !m.phone() {
				bar = m.pal.fg(m.pal.frameFocus).Render("▎")
			}
		}
		if landed {
			heads = append(heads, len(lines))
		}
		for j, s := range spots {
			m.comms.spots[len(lines)+1+j] = s
		}
		add(bar, rows...)
		if selected || !landed && m.sentFrom == m.mainKey {
			start, end = span, len(lines)
		}
		prev = &items[i].msg
	}
	m.mainRowLines = max(1, len(lines)/len(items))
	return append(lines, strings.Repeat(" ", w)), heads, start, end
}

func reportsAsk(it item, asked map[int64]bool) bool {
	return it.stub && slices.ContainsFunc(bus.ReportedEvents(it.msg), func(r bus.ReportRef) bool {
		return r.Mission == it.card && asked[r.Message]
	})
}

func (m *Model) commsSummary() string {
	running, waiting, failed, finished := 0, 0, 0, 0
	for _, c := range m.projectCards(m.view.path) {
		waiting += m.waitingOn(c)
		switch s := mission.MissionStatus(c.Status); {
		case s == mission.StatusFailed:
			failed++
		case s.Finished():
			finished++
		case s == mission.StatusRunning || s == mission.StatusRetrying || s == mission.StatusMerging:
			running++
		}
	}
	elsewhere := 0
	for _, p := range m.commsProjects() {
		if p.chat != m.view.path {
			elsewhere += p.waiting
		}
	}
	muted := m.pal.fg(m.pal.muted)
	parts := []string{muted.Render(fmt.Sprintf("%d running", running))}
	if waiting > 0 {
		parts = append(parts, m.pal.fg(m.pal.stateBlocked).Render(fmt.Sprintf("◆ %d waiting on you", waiting)))
	}
	if failed > 0 {
		parts = append(parts, m.statusColor(string(mission.StatusFailed)).Render(fmt.Sprintf("%d failed", failed)))
	}
	if finished > 0 {
		parts = append(parts, muted.Render(fmt.Sprintf("%d finished", finished)))
	}
	if elsewhere > 0 {
		parts = append(parts, m.pal.fg(m.pal.stateBlocked).Render(fmt.Sprintf("◆ %d elsewhere", elsewhere)))
	}
	if n := len(m.notesFor(m.view.path)); n > 0 && !m.phone() {
		parts = append(parts, muted.Render(plural(n, "note", "notes")))
	}
	return strings.Join(parts, muted.Render(" · "))
}

func (m *Model) commsSide() []sideRow {
	ps := m.commsProjects()
	if len(ps) == 0 {
		return nil
	}
	folded := m.folded[commsSection]
	rows := []sideRow{{kind: entryGroup, label: "Comms", path: commsSection, foldable: true, folded: folded}}
	for _, p := range ps {
		open := (m.view.kind == entryChannel || m.view.kind == entryNotes) && m.view.path == p.chat
		if folded && !open && p.waiting == 0 && p.unread == 0 {
			continue
		}
		rows = append(rows, sideRow{kind: entryChannel, label: p.name, path: p.chat, unread: p.unread, waiting: p.waiting})
		if !open || folded {
			continue
		}
		finished := 0
		for _, c := range m.projectCards(p.chat) {
			if mission.MissionStatus(c.Status).Completed() {
				finished++
				continue
			}
			rows = append(rows, sideRow{kind: entryCommsMission, label: c.Title, path: c.Handle})
		}
		if finished > 0 {
			rows = append(rows, sideRow{kind: entryHeading, label: fmt.Sprintf("✓ %d finished", finished)})
		}
	}
	return rows
}

func (m *Model) missionPin(w, room int) []string {
	c, _ := m.missionCardOf(m.comms.mission)
	m.comms.pinSpots = map[int]commsSpot{}
	muted := m.pal.fg(m.pal.muted)
	in := max(1, w-2)
	out := []string{" " + m.stepBar(c, in)}
	b, waiting := m.waitingBody(c, max(1, in-4))
	boxH := 0
	if waiting {
		boxH = len(b.lines) + 3
	}
	if len(c.Steps) > 0 && len(c.Steps)+boxH+2 <= room {
		for _, s := range c.Steps {
			note := ""
			switch {
			case s.Live:
				note = "running"
			case s.Status != "" && s.Status != "pending":
				note = strings.ReplaceAll(s.Status, "_", " ")
			}
			ink := m.pal.fg(m.pal.text)
			if s.Status == "passed" {
				ink = muted
			}
			tail := muted.Render(note)
			out = append(out, " "+right(m.stepIcon(s)+" "+muted.Render(s.ID+" ")+ink.Render(ansi.Truncate(s.Title, max(1, in-lg.Width(note)-8), "…")), tail, in))
		}
	} else {
		news, _ := cardNews(c)
		out = append(out, " "+m.pal.fg(m.pal.text).Render(news))
	}
	if waiting {
		out = append(out, "")
		if most := max(2, room-len(out)-3); len(b.lines) > most {
			b.lines = append(b.lines[:most-1:most-1], muted.Render("a shows the rest"))
			b.spots[most-1] = commsSpot{handle: c.Handle, ask: -1}
		}
		for i, s := range b.spots {
			m.comms.pinSpots[len(out)+1+i] = s
		}
		state := m.pal.fg(m.pal.stateBlocked).Render("waiting on you")
		out = append(out, indent(m.commsBox(m.pal.fg(m.pal.stateBlocked).Bold(true).Render("◆ Your call"), state, b.lines, in, m.pal.stateBlocked), 1, w)...)
	}
	out = append(out, ruleInset(w, func(w int) string { return m.pal.fg(m.pal.line).Render(strings.Repeat("─", max(0, w))) }))
	for i := range out {
		out[i] = fit(out[i], w)
	}
	return out
}

func (m *Model) missionTalk(w int) ([]string, []int, int, int) {
	if m.comms.loaded != m.threadID {
		return []string{fit(" "+m.pal.fg(m.pal.muted).Render("Loading…"), w)}, nil, 0, 1
	}
	sending, marks := m.outgoingRows(m.threadKey)
	talk := append(slices.Clip(m.thread), sending...)
	if len(talk) == 0 {
		return []string{fit(" "+m.pal.fg(m.pal.muted).Render("Nothing said here yet."), w)}, nil, 0, 1
	}
	byID := map[int64]bus.Message{}
	for _, msg := range talk {
		byID[msg.ID] = msg
	}
	var lines []string
	heads := make([]int, 0, len(m.thread))
	start, end := 0, 0
	for i, msg := range talk {
		span := len(lines)
		grouped := false
		if i == 0 || !sameDay(talk[i-1].CreatedAt, msg.CreatedAt) {
			lines = append(lines, m.dayRule(msg.CreatedAt, w))
		} else if prev := talk[i-1]; prev.Author == msg.Author && prev.Re == msg.Re && msg.CreatedAt.Sub(prev.CreatedAt) < groupWindow {
			grouped = true
		} else {
			lines = append(lines, "")
		}
		l := look{grouped: grouped, selected: i == m.threadCur && m.focus == PaneThread, focused: m.mode == ModeNormal, inThread: true, bare: true}
		if ref := cmp.Or(msg.ReplyTo, msg.Re); ref != 0 && (msg.ReplyTo != 0 || i == 0 || talk[i-1].ID != ref && talk[i-1].Re != ref) {
			l.quote = m.quote(ref, byID, max(1, w-gutter(w)-1))
		}
		if i < len(m.thread) {
			heads = append(heads, len(lines))
		} else {
			l.mark = marks[i-len(m.thread)]
		}
		lines = append(lines, m.cachedMessage(msg, w, l)...)
		if i < len(m.thread) && i == m.threadCur || i >= len(m.thread) && m.sentFrom == m.threadKey {
			start, end = span, len(lines)
		}
	}
	return lines, heads, start, end
}

func (m *Model) missionTitle() (title, state string) {
	c, _ := m.missionCardOf(m.comms.mission)
	return m.cardMark(c) + " " + m.titleStyle(true).Render(c.Title), m.pal.fg(m.cardInk(c)).Render(cardState(c))
}
