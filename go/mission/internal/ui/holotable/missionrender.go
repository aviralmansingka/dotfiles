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

	"mission.local/prototype/internal/app/trackersync"
	"mission.local/prototype/internal/domain/mission"
)

var laneNames = map[MissionLane]string{LaneCall: "YOUR CALL", LaneRunning: "RUNNING", LaneReady: "READY", LaneDone: "DONE"}

const (
	parkedIcon  = "⚑"
	mergingIcon = "⇥"
)

func parkedNotice(c MissionCard) string {
	if c.Parked == "" {
		return "parked"
	}
	return "parked · waits for " + c.Parked
}

func pullName(url string) string {
	if i := strings.LastIndex(url, "/"); i >= 0 {
		return "#" + url[i+1:]
	}
	return ""
}

func waitNotice(c MissionCard) string {
	var parts []string
	switch status := mission.MissionStatus(c.Status); {
	case status == mission.StatusParked:
		parts = append(parts, parkedIcon+" "+parkedNotice(c))
	case status == mission.StatusMerging:
		parts = append(parts, mergingIcon+" merging", c.Merging, pullName(c.PullURL))
	case status == mission.StatusRunning && c.Merging != "":
		return mergingIcon + " " + c.Merging + " · " + pullName(c.PullURL)
	default:
		return ""
	}
	return withNextCheck(strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " · "), c.NextCheck)
}

func withNextCheck(text string, at time.Time) string {
	if at.IsZero() {
		return text
	}
	return text + " · next check " + at.Local().Format("15:04")
}

func (m *Model) missionLaneColor(l MissionLane) color.Color {
	switch l {
	case LaneCall:
		return m.pal.stateBlocked
	case LaneRunning:
		return m.pal.stateClaimed
	case LaneReady:
		return m.pal.stateReady
	}
	return m.pal.muted
}

func (m *Model) laneMark(l MissionLane) string {
	icon := map[MissionLane]string{LaneCall: "◆", LaneRunning: "◉", LaneReady: "○", LaneDone: "✓"}[l]
	return m.pal.fg(m.missionLaneColor(l)).Render(icon)
}

func (m *Model) liveColor(s MissionStep) color.Color {
	if s.Working && !m.motion.off && !m.motion.blinkOn {
		return m.pal.faint
	}
	return m.pal.stateClaimed
}

func (m *Model) stepIcon(s MissionStep) string {
	switch {
	case s.Live:
		return m.pal.fg(m.liveColor(s)).Render("◉")
	case s.Status == "passed":
		return m.pal.fg(m.pal.muted).Render("✓")
	case s.Status == "failed":
		return m.pal.fg(m.pal.alert).Render("✗")
	case s.Status == "needs_changes":
		return m.pal.fg(m.pal.stateBlocked).Render("↺")
	}
	return m.pal.fg(m.pal.faint).Render("◌")
}

func (m *Model) gateIcon(g MissionGate) string {
	switch g.Status {
	case "pending", "changes_requested":
		return m.pal.fg(m.pal.stateBlocked).Render("◇")
	case "accepted":
		return m.pal.fg(m.pal.muted).Render("◇")
	}
	return m.pal.fg(m.pal.faint).Render("◇")
}

func (m *Model) verdictMark(v string) string {
	switch v {
	case "passed":
		return m.pal.fg(m.pal.stateReady).Render("✓")
	case "failed":
		return m.pal.fg(m.pal.alert).Render("✗")
	case "inconclusive":
		return m.pal.fg(m.pal.stateClaimed).Render("…")
	}
	return m.pal.fg(m.pal.faint).Render("·")
}

func (m *Model) progressBar(c MissionCard, room int) string {
	done := 0
	for _, s := range c.Steps {
		if s.Status == "passed" {
			done++
		}
	}
	count := m.pal.fg(m.pal.muted).Render(fmt.Sprintf(" %d/%d", done, len(c.Steps)))
	room -= lg.Width(count)
	stops := m.stations(c)
	if len(stops) == 0 || len(stops) > room {
		n := max(0, min(8, room))
		f := done * n / max(1, len(c.Steps))
		return m.pal.fg(m.pal.accent).Render(strings.Repeat("▰", f)) + m.pal.fg(m.pal.faint).Render(strings.Repeat("▱", n-f)) + count
	}
	track := 0
	if len(stops) > 1 {
		track = min(2, (room-len(stops))/(len(stops)-1))
	}
	lit := m.litStops(c, len(stops))
	var b strings.Builder
	for i, s := range stops {
		if i > 0 && stops[i-1].done && i < lit {
			b.WriteString(m.pal.fg(m.pal.accent).Render(strings.Repeat("━", track)))
		} else if i > 0 {
			b.WriteString(m.pal.fg(m.pal.faint).Render(strings.Repeat("┄", track)))
		}
		if i < lit {
			b.WriteString(s.shown)
		} else {
			b.WriteString(m.pal.fg(m.pal.faint).Render(s.mark))
		}
	}
	return b.String() + count
}

type station struct {
	mark  string
	shown string
	done  bool
}

func (m *Model) stations(c MissionCard) []station {
	var out []station
	for _, s := range c.Steps {
		st := station{shown: m.stepIcon(s), mark: "○", done: s.Status == "passed"}
		switch {
		case st.done:
			st.mark, st.shown = "●", m.pal.fg(m.pal.accent).Render("●")
		case !s.Live && s.Status != "failed" && s.Status != "needs_changes":
			st.shown = m.pal.fg(m.pal.faint).Render("○")
		}
		out = append(out, st)
		for _, g := range c.Gates {
			if g.After == s.ID {
				out = append(out, station{mark: "◇", shown: m.gateIcon(g), done: g.Status == "accepted"})
			}
		}
	}
	return out
}

func (m *Model) stepTitle(s MissionStep, end string, w int) string {
	lead := m.stepIcon(s) + " " + m.pal.fg(m.pal.muted).Render(s.ID+" ")
	title := ansi.Truncate(s.Title, max(1, w-lg.Width(lead)-lg.Width(end)-1), "…")
	return right(lead+m.pal.fg(m.pal.text).Render(title), end, w)
}

func (m *Model) liveLines(s MissionStep, w int) []string {
	muted := m.pal.fg(m.pal.muted)
	since := ""
	if n := len(s.Attempts); n > 0 && !s.Attempts[n-1].Started.IsZero() {
		since = muted.Render(ago(s.Attempts[n-1].Started, m.at))
	}
	if s.Doing != "" && s.Working {
		try := ""
		if len(s.Attempts) > 1 {
			try = muted.Render(fmt.Sprintf("try %d/%d", len(s.Attempts), s.Budget))
		}
		return []string{m.stepTitle(s, since, w), right("  "+muted.Render("› ")+m.typedOut(s.Agent+s.ID, s.Doing, max(1, w-5-lg.Width(try))), try, w)}
	}
	fields := []string{m.runsOn(s)}
	if len(s.Attempts) > 1 {
		fields = append(fields, muted.Render(fmt.Sprintf("try %d/%d", len(s.Attempts), s.Budget)))
	}
	if slices.ContainsFunc(s.Checks, func(ch MissionCheck) bool { return ch.Verdict != "" }) {
		dots := ""
		for _, ch := range s.Checks {
			dots += m.verdictMark(ch.Verdict)
		}
		fields = append(fields, dots)
	}
	if s.Live && !s.Working {
		fields = append(fields, muted.Render("quiet"))
	}
	out, line := []string{m.stepTitle(s, since, w)}, " "
	for i, f := range fields {
		sep := " "
		if i > 0 && line != " " {
			sep = muted.Render(" · ")
		}
		if line != " " && lg.Width(line)+lg.Width(sep)+lg.Width(f) > w {
			out, line, sep = append(out, line), " ", " "
		}
		line += sep + f
	}
	return append(out, line)
}

func (m *Model) ticketText(c MissionCard) string {
	if c.Ticket == "" {
		return ""
	}
	return m.pal.fg(m.pal.link).Render("↗ ") + m.pal.fg(m.pal.link).Underline(true).Render(c.Ticket)
}

func (m *Model) currentStep(c MissionCard) (MissionStep, bool) {
	if len(c.Steps) == 0 {
		return MissionStep{}, false
	}
	return c.Steps[focusStep(c)], true
}

func (m *Model) runsOn(s MissionStep) string {
	if s.Live || s.Running != "" {
		run := m.pal.fg(m.pal.stateClaimed).Render(cmp.Or(s.Running, "default"))
		if s.Model != "" && s.Model != s.Running {
			run += m.pal.fg(m.pal.stateBlocked).Render(" ↻")
		}
		return run
	}
	return m.pal.fg(m.pal.text).Render(cmp.Or(s.Model, "default"))
}

func (m *Model) cardLines(c MissionCard, in int) []string {
	bright, muted := m.pal.fg(m.pal.bright).Bold(true), m.pal.fg(m.pal.muted)
	var l []string
	for i, t := range wrapWords(c.Title, in) {
		if i == 2 {
			break
		}
		l = append(l, bright.Render(t))
	}
	l = append(l, right(m.progressBar(c, in-lg.Width(m.ticketText(c))-1), m.ticketText(c), in))
	cur, ok := m.currentStep(c)
	switch c.Lane {
	case LaneCall:
		if mission.MissionStatus(c.Status) == mission.StatusFailed {
			l = append(l, m.pal.fg(m.pal.alert).Render("✗ failed"))
		}
		if len(c.Conflict) > 0 {
			l = append(l, m.pal.fg(m.pal.stateBlocked).Render("≠ spec conflict"))
		}
		for _, g := range c.Gates {
			if g.Status == "pending" {
				for _, q := range wrapWords(g.ID+" "+g.Question, in-2) {
					l = append(l, m.pal.fg(m.pal.stateBlocked).Render(q))
				}
			}
		}
	case LaneRunning:
		if notice := waitNotice(c); notice != "" {
			for _, row := range wrapWords(notice, max(1, in)) {
				l = append(l, muted.Render(row))
			}
		}
		if mission.MissionStatus(c.Status).AwaitsOutside() {
			break
		}
		live := slices.DeleteFunc(slices.Clone(c.Steps), func(s MissionStep) bool { return !s.Live })
		if len(live) == 0 && ok {
			live = append(live, cur)
		}
		for _, s := range live {
			l = append(l, m.liveLines(s, in)...)
		}
	case LaneReady:
		if mission.MissionStatus(c.Status) == mission.StatusStopped {
			l = append(l, m.pal.fg(m.pal.stateBlocked).Render("■ stopped"))
		} else if ok {
			l = append(l, m.stepTitle(cur, muted.Render(cur.Harness), in))
		}
	case LaneDone:
		l = append(l, muted.Render(c.Status))
	}
	if n := len(pendingEdits(c)); n > 0 {
		l = append(l, m.pal.fg(m.pal.stateClaimed).Render("● "+plural(n, "edit", "edits")+" to review"))
	}
	if n, ok := m.msn.news[c.Handle]; ok && m.at.Sub(n.at) < newsFor {
		l = append(l, right(m.pal.fg(m.pal.accent).Render(n.text), muted.Render(ago(n.at, m.at)), in))
	}
	if g, waits := pendingGate(c); waits {
		l = append(l, "")
		for _, row := range m.missionBarRows(m.gateButtons(c, g), in+2) {
			l = append(l, cut(row, 1, in+1))
		}
	}
	return l
}

func (m *Model) missionCard(c MissionCard, w int, selected bool) []string {
	body := m.cardLines(c, w-4)
	return strings.Split(m.box(w, len(body)+2, "", strings.Join(body, "\n"), selected), "\n")
}

func (m *Model) missionFindButton() string {
	return m.pal.fg(m.pal.accent).Bold(true).Render("⌕")
}

func (m *Model) missionHeader(w int) []string {
	es := m.pal.fg(m.frameColor(false))
	row := func(s string) string { return es.Render("│") + fit(s, w-2) + es.Render("│") }
	scope, other := cmp.Or(m.msn.repo, "all repos"), "every repo"
	if m.msn.all {
		scope, other = "all repos", "only "+m.msn.repo
	}
	scope = m.pal.fg(m.pal.bright).Render(scope)
	if m.msn.repo != "" {
		if m.phone() {
			scope += "  " + m.pal.fg(m.pal.accent).Render(other)
		} else {
			scope += "  " + m.pal.fg(m.pal.accent).Render("space a") + m.pal.fg(m.pal.muted).Render(" "+other)
		}
	}
	title := m.burger() + " " + m.titleStyle(true).Render("missions") + "  " + scope
	behind := m.behindLines(m.shownMissions(), w-3)
	var counts, compact []string
	for _, l := range missionLanes {
		mark := m.laneMark(l) + " "
		name := m.pal.fg(m.pal.text).Render(strings.ToLower(laneNames[l])) + " "
		count := m.pal.fg(m.pal.faint).Render(fmt.Sprint(len(m.laneCards(l))))
		counts = append(counts, mark+name+count)
		if l == LaneDone {
			mark += name
		}
		compact = append(compact, mark+count)
	}
	tally := strings.Join(counts, m.pal.fg(m.pal.faint).Render(" │ "))
	if lg.Width(tally) > w-3 {
		tally = strings.Join(counts, " ")
	}
	if lg.Width(tally) > w-3 {
		tally = strings.Join(compact, " ")
	}
	lines := []string{m.edge(w, "╭", "╮", false), row(right(title, m.missionFindButton()+" ", w-2))}
	for _, l := range behind {
		lines = append(lines, row(" "+l))
	}
	lines = append(lines, m.edge(w, "├", "┤", false), row(" "+tally))
	return append(lines, m.bottomEdgeAt(w, w, m.notice(), false))
}

func (m *Model) behindLines(cards []MissionCard, w int) []string {
	var targets []string
	writes, cause := map[string]int{}, map[string]string{}
	for _, c := range cards {
		if c.Waiting == 0 {
			continue
		}
		if !slices.Contains(targets, c.Target) {
			targets = append(targets, c.Target)
		}
		writes[c.Target] += c.Waiting
		cause[c.Target] = cmp.Or(cause[c.Target], c.SyncError)
	}
	var out []string
	for _, t := range targets {
		muted, line := m.pal.fg(m.pal.muted), "⇡ "+t+" is behind by "+trackersync.Writes(writes[t])
		why := strings.Join(strings.Fields(cause[t]), " ")
		switch {
		case why == "":
			out = append(out, muted.Render(line))
		case lg.Width(line+" · "+why) <= w:
			out = append(out, m.pal.fg(m.pal.alert).Render(line)+muted.Render(" · "+why))
		default:
			out = append(out, m.pal.fg(m.pal.alert).Render(line))
			rows := wrapWords(why, w-2)
			if m.phone() && len(rows) > 3 {
				rows = rows[:3]
				rows[2] = strings.TrimRight(fit(rows[2], w-3), " ") + "…"
			}
			for _, l := range rows {
				out = append(out, muted.Render("  "+l))
			}
		}
	}
	return out
}

func (m *Model) conflictLines(c MissionCard, w int) []string {
	if len(c.Conflict) == 0 {
		return nil
	}
	muted, text, blocked := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text), m.pal.fg(m.pal.stateBlocked)
	out := []string{blocked.Bold(true).Render("≠ SPEC CONFLICT") + muted.Render("  the ticket and the mission both changed")}
	version := func(name, body, other string) {
		var lines []string
		for _, l := range onlyIn(body, other) {
			lines = append(lines, wrapWords(l, w-11)...)
		}
		if len(lines) > 6 {
			lines = append(lines[:6], "…")
		}
		for i, l := range lines {
			lead := ""
			if i == 0 {
				lead = name
			}
			out = append(out, muted.Render(fit(lead, 9))+text.Render(l))
		}
	}
	for _, ch := range c.Conflict {
		out = append(out, inspectorHead(m, ch.Part))
		version("mission", ch.Mission, ch.Tracker)
		version("ticket", ch.Tracker, ch.Mission)
	}
	for _, l := range wrapWords("Comment /keep mission or /keep tracker on the ticket, or run mission tracker keep "+c.Handle+" mission|tracker", w-2) {
		out = append(out, muted.Render(l))
	}
	return append(out, "")
}

func onlyIn(body, other string) []string {
	shared := strings.Split(other, "\n")
	var out []string
	for _, l := range strings.Split(body, "\n") {
		if strings.TrimSpace(l) != "" && !slices.Contains(shared, l) {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return []string{"nothing here"}
	}
	return out
}

func (m *Model) noMissions(w int) string {
	if n := len(m.laneCards(LaneDone)); n > 0 {
		return fit(m.pal.fg(m.pal.muted).Render(fmt.Sprintf(" Nothing running or ready. d shows %d done.", n)), w)
	}
	empty := "No missions in " + cmp.Or(m.msn.repo, "any repo") + "."
	if m.msn.repo != "" && !m.msn.all {
		empty += " space a shows every repo."
	}
	return fit(" "+m.pal.fg(m.pal.muted).Render(empty), w)
}

func wholeCards(lines []string, owners []int, room int) []string {
	if room >= len(lines) {
		return lines
	}
	for room = max(0, room); room > 0 && owners[room] >= 0 && owners[room] == owners[room-1]; {
		room--
	}
	return lines[:room]
}

func (m *Model) missionBoard(w, h, covered int) []string {
	out := m.missionHeader(w)
	rows := max(0, h-len(out)-1)
	switch {
	case !m.msn.loaded:
		out = append(out, fit(" "+m.pal.fg(m.pal.muted).Render("Loading…"), w))
	case len(m.boardOrder()) == 0:
		out = append(out, m.noMissions(w))
	case m.phone():
		cards, owners, sel := m.phoneCards(w)
		at := m.scrolledTo(sel-1, len(cards), rows)
		cards, owners = cards[at:], owners[at:]
		if covered > 0 {
			cards = wholeCards(cards, owners, rows-covered)
		}
		out = append(out, cards...)
	default:
		out = append(out, m.missionColumns(w, rows, covered)...)
		if y := m.lanesBottom(w); covered == 0 && rows-y >= peekLeast {
			out = append(out[:len(out)-rows+y], m.missionPeek(w, rows-y)...)
		}
	}
	m.drawMoves(out, w, h)
	done := "show done"
	if m.msn.showDone {
		done = "hide done"
	}
	sel, _, _ := m.selectedCard()
	var keys []string
	if mv, ok := m.nextMove(sel); ok {
		keys = append(keys, "s", mv.hint)
	}
	if _, waits := pendingGate(sel); waits {
		keys = append(keys, "a", "answer")
	}
	keys = append(keys, "n", "new", "d", done, "/", "find", "space", "more", "?", "keys")
	foot := m.keyHints(keys...)
	return append(pad(out, w, h-1), fit(" "+foot, w))
}

func (m *Model) missionColumns(w, rows, covered int) []string {
	lanes := m.visibleLanes()
	cw := w / len(lanes)
	var cols [][]string
	for _, l := range lanes {
		col, owners := m.laneColumn(l, cw)
		if covered > 0 {
			col = wholeCards(col, owners, rows-covered)
		}
		cols = append(cols, pad(col, cw, rows))
	}
	var out []string
	for i := 0; i < rows; i++ {
		row := ""
		for _, col := range cols {
			row += fit(col[i], cw)
		}
		out = append(out, fit(row, w))
	}
	return out
}

func (m *Model) keyHints(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, m.pal.fg(m.pal.insert).Bold(true).Render(pairs[i])+" "+m.pal.fg(m.pal.muted).Render(pairs[i+1]))
	}
	return strings.Join(parts, "  ")
}

func (m *Model) lanePill(c MissionCard) string {
	name := laneNames[c.Lane]
	switch mission.MissionStatus(c.Status) {
	case mission.StatusStopped, mission.StatusFailed, mission.StatusCanceled, mission.StatusParked, mission.StatusMerging:
		name = strings.ToUpper(c.Status)
	}
	return m.pill(m.missionLaneColor(c.Lane), m.pal.pillText, true, name)
}

func (m *Model) missionHead(c MissionCard, in int) []string {
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	back := ""
	if m.drawer() {
		back = m.pal.fg(m.pal.title).Bold(true).Render("‹") + " "
	}
	if m.phone() {
		return m.phoneMissionHead(c, back, in)
	}
	head := []string{
		right(back+m.lanePill(c)+"  "+m.titleStyle(true).Render(c.Title), m.ticketText(c)+"  "+m.missionFindButton(), in),
		muted.Render(c.Handle) + muted.Render("  ·  ") + m.progressBar(c, in/2),
	}
	if c.Captain != "" {
		head[1] += muted.Render("  ·  captain ") + m.pal.fg(m.pal.roleCaptain).Render(c.Captain)
	}
	if notice := waitNotice(c); notice != "" {
		for _, row := range wrapWords(notice, in) {
			head = append(head, muted.Render(row))
		}
	}
	head = append(head, "")
	for i, l := range wrapWords(c.Goal, in-7) {
		lead := muted.Render("goal   ")
		if i > 0 {
			lead = "       "
		}
		head = append(head, lead+text.Render(l))
	}
	head = append(head, m.waitingLines(c, in)...)
	for _, l := range m.behindLines([]MissionCard{c}, in) {
		head = append(head, fit(l, in))
	}
	return append(head, m.missionTabs(c), m.pal.fg(m.pal.line).Render(strings.Repeat("─", in)))
}

func (m *Model) phoneMissionHead(c MissionCard, back string, in int) []string {
	head := []string{right(back+m.lanePill(c), m.ticketText(c)+"  "+m.missionFindButton(), in)}
	for _, l := range clampWords(c.Title, in, 2) {
		head = append(head, m.titleStyle(true).Render(l))
	}
	head = append(head, m.progressBar(c, in))
	if mission.MissionStatus(c.Status) == mission.StatusParked {
		for _, row := range wrapWords(parkedIcon+" "+parkedNotice(c), in) {
			head = append(head, m.pal.fg(m.pal.muted).Render(row))
		}
	}
	for _, l := range clampWords(c.Goal, in, 2) {
		head = append(head, m.pal.fg(m.pal.text).Render(l))
	}
	head = append(head, m.waitingLines(c, in)...)
	for _, l := range m.behindLines([]MissionCard{c}, in) {
		head = append(head, fit(l, in))
	}
	return append(head, m.missionTabs(c), m.pal.fg(m.pal.line).Render(strings.Repeat("─", in)))
}

func clampWords(s string, w, n int) []string {
	rows := wrapWords(s, w)
	if len(rows) > n {
		rows = rows[:n]
		rows[n-1] = strings.TrimRight(ansi.Truncate(rows[n-1], w-1, ""), " ") + "…"
	}
	return rows
}

func (m *Model) waitingLines(c MissionCard, in int) []string {
	g, waits := pendingGate(c)
	if !waits || m.msn.edits {
		return nil
	}
	var out []string
	for _, l := range wrapWords("◆ "+g.ID+" "+g.Question, in) {
		out = append(out, m.pal.fg(m.pal.stateBlocked).Bold(true).Render(l))
	}
	return out
}

const (
	tapToChange = "tap to change"
	modelRow    = -2
)

func missionRoom(h, head int) int { return max(0, h-3-head) }

func stepCols(in int) int { return min(60, in/2) }

func (m *Model) phoneMission(c MissionCard, in int) (body []string, owners []int) {
	body = m.conflictLines(c, in)
	owners = slices.Repeat([]int{-1}, len(body))
	steps, rows := m.phoneSteps(c, in)
	body, owners = append(body, steps...), append(owners, rows...)
	if rows := wrapWords(c.Goal, in); len(rows) > 2 && m.msn.pick == nil {
		body = append(body, "", inspectorHead(m, "goal"))
		for _, l := range rows {
			body = append(body, m.pal.fg(m.pal.text).Render(l))
		}
	}
	body = append(body, "", m.pal.fg(m.pal.muted).Render(c.Handle))
	if c.Captain != "" {
		body = append(body, m.pal.fg(m.pal.muted).Render("captain ")+m.pal.fg(m.pal.roleCaptain).Render(c.Captain))
	}
	return body, owners
}

func (m *Model) missionPage(c MissionCard, w, h int) []string {
	in := w - 4
	head := m.missionHead(c, in)
	room := max(0, h-2-len(head))
	var body []string
	if m.msn.edits {
		body = m.editThread(c, in, h-3-len(head))
	} else if m.phone() {
		body, _ = m.phoneMission(c, in)
		body = body[m.scrolledTo(0, len(body), missionRoom(h, len(head))):]
	} else {
		lw := stepCols(in)
		steps, _ := m.stepList(c, lw-2, m.msn.step)
		left, right := pad(steps, lw, room), append(m.conflictLines(c, in-lw), m.inspector(c, in-lw, m.msn.step)...)
		for i := range left {
			r := ""
			if i < len(right) {
				r = right[i]
			}
			body = append(body, fit(left[i], lw)+fit(r, in-lw))
		}
	}
	lines := append(head, body...)
	var keys []string
	if mv, ok := m.nextMove(c); ok {
		keys = append(keys, "s", mv.hint)
	}
	foot := m.keyHints(append(keys, "a", "answer", "m", "model", "e", "edits", "esc", "board", "space", "more", "?", "keys")...)
	if m.msn.edits {
		foot = m.editHints(c)
	}
	if m.msn.pick != nil {
		foot = m.keyHints("tab", "trooper/judge", "h/l", "harness", "j/k", "model", "↵", "save", "esc", "cancel")
	}
	if n := m.notice(); n != "" && m.msn.pick == nil {
		foot = n + "  " + foot
	}
	box := strings.Split(m.box(w, h-1, "", strings.Join(lines, "\n"), true), "\n")
	if n := m.notice(); n != "" && m.phone() {
		box[len(box)-1] = m.bottomEdge(w, n, true)
	}
	return append(box, fit(" "+foot, w))
}

func (m *Model) stepList(c MissionCard, w, sel int) (out []string, owners []int) {
	muted := m.pal.fg(m.pal.muted)
	rail, rw := stepRail(c.Steps)
	add := func(owner int, line string) { out, owners = append(out, fit(line, w)), append(owners, owner) }
	for i, s := range c.Steps {
		if rail[i].join != "" {
			add(-1, muted.Render(rail[i].join))
		}
		lanes := m.railCells(rail[i], rw, "")
		var dots string
		for _, ch := range s.Checks {
			dots += m.verdictMark(ch.Verdict)
		}
		r1 := right(m.railCells(rail[i], rw, m.stepIcon(s))+" "+muted.Render(s.ID)+" "+m.pal.fg(m.pal.bright).Render(s.Title), dots, w)
		r2 := lanes + "    " + muted.Render(s.Harness+" · ") + m.runsOn(s)
		if i == sel {
			r1, r2 = paint(r1, w, m.pal.selBg), paint(r2, w, m.pal.selBg)
		}
		add(i, r1)
		if !m.phone() {
			add(i, r2)
		}
		for _, g := range c.Gates {
			if g.After == s.ID {
				add(i, lanes+" "+m.gateIcon(g)+" "+m.pal.fg(m.pal.stateBlocked).Render(g.ID)+" "+m.gateWord(g))
			}
		}
	}
	return out, owners
}

func (m *Model) gateWord(g MissionGate) string {
	switch g.Status {
	case "pending":
		return m.pal.fg(m.pal.stateBlocked).Render("waiting on you")
	case "changes_requested":
		return m.pal.fg(m.pal.stateBlocked).Render("changes asked")
	case "accepted":
		return m.pal.fg(m.pal.muted).Render("accepted")
	}
	return m.pal.fg(m.pal.faint).Render("not reached")
}

func inspectorHead(m *Model, name string) string {
	return m.pal.fg(m.pal.faint).Render(strings.ToUpper(name))
}

func (m *Model) inspector(c MissionCard, w, step int) []string {
	if len(c.Steps) == 0 {
		return []string{m.pal.fg(m.pal.muted).Render("This mission has no steps yet.")}
	}
	s := c.Steps[step]
	muted := m.pal.fg(m.pal.muted)
	out := []string{m.titleStyle(true).Render(s.ID+" · "+s.Title) + "  " + muted.Render(s.Status), ""}
	out = append(out, m.needsLines(c, s, w)...)
	if m.msn.pick != nil {
		return append(out, m.pickLines(s, w)...)
	}
	out = append(out, m.runLines(s, w)...)
	if len(s.Checks) > 0 {
		out = append(append(out, "", inspectorHead(m, "verifiers")), m.checkLines(s, w)...)
	}
	return append(out, m.historyLines(s, w)...)
}

func (m *Model) pickLines(s MissionStep, w int) (out []string) {
	p := m.msn.pick
	muted, text, bright := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text), m.pal.fg(m.pal.bright)
	{
		out = append(out, inspectorHead(m, "runs on")+muted.Render("   writes the step's "+map[bool]string{false: "harness and model labels", true: "judge_model label"}[p.judge]), "")
		for _, r := range []struct {
			judge     bool
			name, run string
		}{{false, "trooper  ", s.Harness + " · " + cmp.Or(s.Model, "default")}, {true, "judge    ", judgeHarnesses[0] + " · " + cmp.Or(s.Judge, "default")}} {
			row := "  " + muted.Render(r.name) + text.Render(r.run)
			if r.judge == p.judge {
				row = paint(m.pal.fg(m.pal.insert).Render("▸ ")+bright.Render(r.name)+text.Render(r.run), min(w, 44), m.pal.selBg)
			}
			out = append(out, row)
		}
		out = append(out, "")
		hs := ""
		for i, h := range p.harnesses() {
			if i == p.harness {
				hs += m.tag(m.pal.selBg, m.pal.bright, true, " "+h+" ") + " "
			} else {
				hs += muted.Render(" "+h+" ") + " "
			}
		}
		out = append(out, muted.Render("harness ")+hs, "")
		cur, on := p.harnesses()[p.harness], s.Model
		if p.judge {
			on = s.Judge
		}
		for i, o := range m.modelOptions(cur) {
			dot := "  "
			if (p.judge || cur == s.Harness) && o == on {
				dot = m.pal.fg(m.pal.accent).Render("● ")
			}
			name := cmp.Or(o, "default")
			row := dot + bright.Render(name)
			if o == "" {
				row = dot + bright.Render(name) + muted.Render("  the harness's own")
			}
			if i == p.model {
				row = paint(row, min(w, 44), m.pal.selBg)
			}
			out = append(out, row)
		}
		if p.judge {
			return append(out, "", muted.Render("  the next judge turn on "+s.ID+" uses it"))
		}
		if s.Live {
			out = append(out, "", m.pal.fg(m.pal.stateClaimed).Render("◉ ")+muted.Render(fmt.Sprintf("attempt #%d keeps %s", len(s.Attempts), cmp.Or(s.Running, "its model"))))
		}
		out = append(out, muted.Render(fmt.Sprintf("  attempt #%d starts on the new model", len(s.Attempts)+1)))
		return out
	}
}

func (m *Model) runLines(s MissionStep, w int) (out []string) {
	muted, text, bright := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text), m.pal.fg(m.pal.bright)
	change := "   m to change"
	switch {
	case m.msn.open == "":
		change = ""
	case m.phone():
		change = "   " + tapToChange
	}
	out = append(out, inspectorHead(m, "runs on")+muted.Render(change))
	if s.Judged != "" {
		out[len(out)-1] = inspectorHead(m, "runs on")
	}
	if s.Frozen != "" {
		for _, l := range wrapWords("frozen: "+s.Frozen, w-2) {
			out = append(out, muted.Render(l))
		}
	}
	tr := bright.Render("trooper  ") + muted.Render(s.Harness+" · ")
	switch {
	case s.Live && s.Model != "" && s.Model != s.Running:
		tr += m.pal.fg(m.pal.stateClaimed).Render(cmp.Or(s.Running, "default")) + muted.Render(" now ") + m.pal.fg(m.pal.stateBlocked).Render("↻ ") + bright.Render(s.Model) + muted.Render(" next")
	case s.Live:
		tr += m.pal.fg(m.pal.stateClaimed).Render(cmp.Or(s.Running, "default")) + muted.Render(" now")
	default:
		tr += text.Render(cmp.Or(s.Model, "default"))
	}
	out = append(out, tr, bright.Render("judge    ")+muted.Render(judgeHarnesses[0]+" · ")+text.Render(cmp.Or(s.Judge, "default")))
	return out
}

func (m *Model) checkLines(s MissionStep, w int) (out []string) {
	text := m.pal.fg(m.pal.text)
	{
		for _, ch := range s.Checks {
			for i, l := range wrapWords(m.checkText(ch.Name), w-4) {
				lead := m.verdictMark(ch.Verdict) + " "
				if i > 0 {
					lead = "    "
				} else if strings.HasPrefix(ch.Name, "cmd:") {
					lead += m.pal.fg(m.pal.faint).Render("$ ")
				}
				out = append(out, lead+text.Render(l))
			}
		}
	}
	return out
}

func (m *Model) historyLines(s MissionStep, w int) (out []string) {
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	if s.Acceptance != "" {
		out = append(out, "", inspectorHead(m, "acceptance"))
		for _, l := range wrapWords(s.Acceptance, w-2) {
			out = append(out, text.Render(l))
		}
	}
	if len(s.Attempts) > 0 {
		out = append(out, "", inspectorHead(m, "attempts"))
		for n, a := range s.Attempts {
			mark := muted.Render(a.Status)
			switch {
			case a.Active:
				mark = m.pal.fg(m.liveColor(s)).Render("◉ running")
			case a.Status == "succeeded":
				mark = m.pal.fg(m.pal.stateReady).Render("✓")
			case a.Status == "failed":
				mark = m.pal.fg(m.pal.alert).Render("✗ failed")
			}
			row := muted.Render(fmt.Sprintf("#%d  ", n+1)) + text.Render(cmp.Or(a.Model, "default")) + "  " + mark
			if a.Agent != "" {
				row += muted.Render("  " + a.Agent)
			}
			if !a.Started.IsZero() {
				row += muted.Render(" · " + ago(a.Started, m.at))
			}
			out = append(out, row)
		}
	}
	return out
}

func (m *Model) missionJumpRow(c MissionCard) string {
	row := " " + m.laneMark(c.Lane) + " "
	if c.Ticket != "" {
		row += m.pal.fg(m.pal.link).Render(c.Ticket) + " "
	}
	if c.Repo != m.msn.repo {
		row += m.pal.fg(m.pal.muted).Render(c.Repo) + " "
	}
	return row + m.pal.fg(m.pal.text).Render(c.Title) + " "
}

func (m *Model) missionsPane(w, h int) []string {
	bar := m.missionBar()
	if bar == nil {
		return m.missionsBody(w, h)
	}
	h -= missionBarH
	return append(m.missionsBody(w, h+1)[:h], m.missionBarRows(bar, w)...)
}

func (m *Model) missionsBody(w, h int) []string {
	var finder, pane []string
	if m.mode == ModeJump {
		finder = m.pickBox(m.jumpRows(), w, h-1, m.jump.sel)
	}
	if c, ok := m.openMission(); ok {
		pane = pad(m.missionPage(c, w, h-len(finder)), w, h)
	} else {
		pane = m.missionBoard(w, h, len(finder))
	}
	for i, row := range finder {
		pane[h-1-len(finder)+i] = fit(" "+row, w)
	}
	if m.mode == ModeJump || m.mode == ModeLabel {
		pane[h-1] = fit(" "+m.filter.View(), w)
	}
	return pane
}

func (m *Model) phoneCards(w int) (lines []string, owners []int, selAt int) {
	n := 0
	for _, l := range m.visibleLanes() {
		lane := m.laneCards(l)
		if len(lane) == 0 {
			continue
		}
		lines, owners = append(lines, fit(" "+m.laneMark(l)+" "+m.pal.fg(m.pal.muted).Render(laneNames[l]), w)), append(owners, -1)
		for _, c := range lane {
			if c.Handle == m.msn.sel {
				selAt = len(lines)
			}
			card := m.missionCard(c, w, c.Handle == m.msn.sel)
			lines, owners = append(lines, card...), append(owners, slices.Repeat([]int{n}, len(card))...)
			n++
		}
	}
	return lines, owners, selAt
}

func (m *Model) laneColumn(l MissionLane, w int) (lines []string, owners []int) {
	lane := m.laneCards(l)
	lines = []string{fit(" "+m.laneMark(l)+" "+m.pal.fg(m.pal.muted).Render(laneNames[l]+fmt.Sprintf(" %d", len(lane))), w), ""}
	owners = []int{-1, -1}
	n := 0
	lanes := m.visibleLanes()
	for _, before := range lanes[:slices.Index(lanes, l)] {
		n += len(m.laneCards(before))
	}
	for i, c := range lane {
		card := m.missionCard(c, w-1, c.Handle == m.msn.sel)
		lines, owners = append(lines, card...), append(owners, slices.Repeat([]int{n + i}, len(card))...)
	}
	return lines, owners
}

func right(l, r string, w int) string {
	gap := w - lg.Width(l) - lg.Width(r)
	if gap < 1 {
		return fit(l, max(0, w-lg.Width(r)-1)) + " " + r
	}
	return l + strings.Repeat(" ", gap) + r
}

func (m *Model) checkText(name string) string {
	if cmd, ok := strings.CutPrefix(name, "cmd:"); ok {
		return strings.TrimSpace(cmd)
	}
	return name
}
