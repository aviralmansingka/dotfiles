package holotable

import (
	"context"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/app/spend"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/usage"
)

type ClonesSource interface {
	Usage(ctx context.Context, f usage.Filter) ([]usage.Turn, error)
}

func WithClones(src ClonesSource, rates spend.Rates) Option {
	return func(m *Model) { m.clones.src, m.clones.rates = src, rates }
}

const (
	clonesRefresh = 15 * time.Second
	clonesFoldAt  = 8
	clonesDays    = 7
)

var clonesWindows = []string{"today", "7 days", "all"}

var clonesSpans = []int{60, 90, 120, 180, 240, 360, 480, 720, 1440}

type clonesState struct {
	src      ClonesSource
	rates    spend.Rates
	turns    []usage.Turn
	loaded   bool
	err      error
	seq      int
	window   int
	cursor   int
	turnSel  int
	zoomSet  bool
	zoomIdx  int
	center   int
	unfolded map[string]bool
	gx, gy   int
	dayOn    bool
	dayAgo   int
}

type (
	clonesMsg struct {
		seq   int
		turns []usage.Turn
		err   error
	}
	clonesTickMsg struct{}
	laneThreadMsg struct {
		actor  string
		thread int64
		msgs   []bus.Message
		err    error
	}
)

type lane struct {
	actor, harness, model, machine, mission, step, session string
	thread                                                 int64
	turns                                                  []usage.Turn
	start, end                                             time.Time
	open                                                   bool
	usd                                                    float64
	priced, unpriced                                       int
}

func (l *lane) agentTime() time.Duration {
	var d time.Duration
	for _, t := range l.turns {
		d += t.Duration()
	}
	return d
}

func (l *lane) burn(at time.Time) float64 {
	if !l.open || l.priced == 0 {
		return 0
	}
	h := at.Sub(l.start).Hours()
	if h <= 0 {
		return 0
	}
	return l.usd / h
}

type laneGroup struct {
	mission string
	lanes   []*lane
}

const (
	rowGroup = iota
	rowLane
	rowFolded
)

type laneRow struct {
	kind  int
	group *laneGroup
	lane  *lane
	done  []*lane
}

func (m *Model) clonesFilter() usage.Filter {
	if m.clones.window == 2 {
		return usage.Filter{}
	}
	return usage.Filter{Since: dayStart(now()).AddDate(0, 0, -(clonesDays - 1))}
}

func (m *Model) loadClones() tea.Cmd {
	if m.clones.src == nil {
		return nil
	}
	m.clones.seq++
	ctx, src, seq, f := m.ctx, m.clones.src, m.clones.seq, m.clonesFilter()
	return func() tea.Msg {
		turns, err := src.Usage(ctx, f)
		return clonesMsg{seq, turns, err}
	}
}

func (m *Model) updateClones(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case clonesMsg:
		if v.seq != m.clones.seq {
			return nil, true
		}
		m.clones.err = v.err
		if v.err == nil {
			m.clones.turns, m.clones.loaded = v.turns, true
		}
		m.rebuildSide()
		if m.live && m.view.kind == entryClones {
			return tea.Tick(clonesRefresh, func(time.Time) tea.Msg { return clonesTickMsg{} }), true
		}
		return nil, true
	case laneThreadMsg:
		if v.err != nil || len(v.msgs) == 0 {
			m.flash = fmt.Sprintf("✗ %s ran from thread #%d, which this bus no longer has", v.actor, v.thread)
			return nil, true
		}
		cmd := m.goToMessage(v.msgs[0])
		m.flash = fmt.Sprintf("%s ran headless from this thread; dispatch turns have no Rex pane", v.actor)
		return cmd, true
	case clonesTickMsg:
		if m.view.kind != entryClones {
			return nil, true
		}
		return m.loadClones(), true
	}
	return nil, false
}

func dayStart(t time.Time) time.Time {
	y, mo, d := t.Date()
	return time.Date(y, mo, d, 0, 0, 0, 0, t.Location())
}

func (m *Model) lanes() []*lane {
	byKey := map[string]*lane{}
	var out []*lane
	for _, t := range m.clones.turns {
		t.Started, t.Ended = t.Started.In(time.Local), t.Ended.In(time.Local)
		k := t.Actor + "\x00" + t.Harness + "\x00" + t.Session
		l := byKey[k]
		if l == nil {
			l = &lane{actor: t.Actor, harness: t.Harness, session: t.Session, mission: t.Mission, thread: t.Thread, start: t.Started}
			byKey[k] = l
			out = append(out, l)
		}
		l.turns = append(l.turns, t)
		l.model, l.machine, l.step = cmpOr(t.Model, l.model), cmpOr(t.Machine, l.machine), cmpOr(t.Step, l.step)
		if t.Started.Before(l.start) {
			l.start = t.Started
		}
		if t.Ended.After(l.end) {
			l.end = t.Ended
		}
		l.open = t.Open
		p := m.clones.rates.Price(t)
		if p.Basis == spend.Unpriced {
			l.unpriced++
		} else {
			l.priced++
			l.usd += p.USD
		}
	}
	for _, l := range out {
		slices.SortFunc(l.turns, func(a, b usage.Turn) int { return a.Started.Compare(b.Started) })
		if l.open {
			l.end = now().In(time.Local)
		}
	}
	slices.SortStableFunc(out, func(a, b *lane) int { return a.start.Compare(b.start) })
	return out
}

func (m *Model) runningLanes() int {
	n := 0
	for _, l := range m.lanes() {
		if l.open {
			n++
		}
	}
	return n
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (m *Model) dayLanes(dayAgo int) []*lane {
	from := dayStart(now()).AddDate(0, 0, -dayAgo)
	to := from.AddDate(0, 0, 1)
	var out []*lane
	for _, l := range m.lanes() {
		if !l.start.Before(from) && l.start.Before(to) {
			out = append(out, l)
		}
	}
	return out
}

func (m *Model) laneRows(dayAgo int) []laneRow {
	var groups []*laneGroup
	byMission := map[string]*laneGroup{}
	for _, l := range m.dayLanes(dayAgo) {
		g := byMission[l.mission]
		if g == nil {
			g = &laneGroup{mission: l.mission}
			byMission[l.mission] = g
			groups = append(groups, g)
		}
		g.lanes = append(g.lanes, l)
	}
	var rows []laneRow
	for _, g := range groups {
		rows = append(rows, laneRow{kind: rowGroup, group: g})
		var done, live []*lane
		for _, l := range g.lanes {
			if l.open {
				live = append(live, l)
			} else {
				done = append(done, l)
			}
		}
		if len(done) > clonesFoldAt && !m.clones.unfolded[g.mission] {
			rows = append(rows, laneRow{kind: rowFolded, group: g, done: done})
		} else {
			for _, l := range done {
				rows = append(rows, laneRow{kind: rowLane, group: g, lane: l})
			}
		}
		for _, l := range live {
			rows = append(rows, laneRow{kind: rowLane, group: g, lane: l})
		}
	}
	return rows
}

func selectableRows(rows []laneRow) []int {
	var out []int
	for i, r := range rows {
		if r.kind != rowGroup {
			out = append(out, i)
		}
	}
	return out
}

func (m *Model) clonesDay() (int, bool) {
	if m.clones.window == 0 {
		return 0, true
	}
	return m.clones.dayAgo, m.clones.dayOn
}

func (m *Model) selectedLaneRow(rows []laneRow) (laneRow, int, bool) {
	sel := selectableRows(rows)
	if len(sel) == 0 {
		return laneRow{}, -1, false
	}
	m.clones.cursor = max(0, min(m.clones.cursor, len(sel)-1))
	return rows[sel[m.clones.cursor]], sel[m.clones.cursor], true
}

func minuteOf(t time.Time, day time.Time) int { return int(t.Sub(day).Minutes()) }

func (m *Model) clonesFit(dayAgo int, rows []laneRow) (int, int) {
	day := dayStart(now()).AddDate(0, 0, -dayAgo)
	lo, hi := 24*60, 0
	for _, r := range rows {
		ls := []*lane{r.lane}
		if r.kind == rowFolded {
			ls = r.done
		}
		for _, l := range ls {
			if l == nil {
				continue
			}
			lo = min(lo, minuteOf(l.start, day))
			hi = max(hi, minuteOf(l.end, day))
		}
	}
	if dayAgo == 0 {
		hi = max(hi, minuteOf(now(), day)+15)
	}
	if lo > hi {
		lo, hi = 8*60, 18*60
	}
	lo, hi = lo-10, hi+10
	idx := len(clonesSpans) - 1
	for i, s := range clonesSpans {
		if s >= hi-lo {
			idx = i
			break
		}
	}
	return idx, (lo + hi) / 2
}

func (m *Model) clonesAxis(dayAgo int, rows []laneRow) (int, int) {
	if !m.clones.zoomSet {
		idx, c := m.clonesFit(dayAgo, rows)
		return c - clonesSpans[idx]/2, clonesSpans[idx]
	}
	return m.clones.center - clonesSpans[m.clones.zoomIdx]/2, clonesSpans[m.clones.zoomIdx]
}

func (m *Model) laneRow() (laneRow, bool) {
	day, on := m.clonesDay()
	if !on {
		return laneRow{}, false
	}
	r, _, ok := m.selectedLaneRow(m.laneRows(day))
	return r, ok
}

func (m *Model) cycleClonesWindow() tea.Cmd {
	c := &m.clones
	c.window = (c.window + 1) % len(clonesWindows)
	c.dayOn, c.zoomSet, c.cursor, c.turnSel, c.gx = false, false, 0, -1, clonesDays-1
	return m.loadClones()
}

func (m *Model) clonesAct(act action) tea.Cmd {
	c := &m.clones
	delta, moves := map[action]int{actDown: 1, actUp: -1, actHalfDown: 10, actHalfUp: -10, actTop: -1 << 30, actBottom: 1 << 30}[act]
	switch act {
	case actWindow:
		return m.cycleClonesWindow()
	case actOpenAgent:
		return m.openLaneAgent()
	}
	day, on := m.clonesDay()
	if !on {
		switch {
		case moves:
			c.gy = clampMove(c.gy, delta, len(m.gridAgents()))
		case act == actLeft:
			c.gx = max(0, c.gx-1)
		case act == actRight:
			c.gx = min(clonesDays-1, c.gx+1)
		case act == actOpen:
			c.dayOn, c.dayAgo, c.zoomSet, c.cursor, c.turnSel = true, clonesDays-1-c.gx, false, 0, -1
		}
		return nil
	}
	rows := m.laneRows(day)
	switch {
	case moves:
		c.cursor, c.turnSel = clampMove(c.cursor, delta, len(selectableRows(rows))), -1
	case act == actLeft:
		m.stepTurn(day, rows, -1)
	case act == actRight:
		m.stepTurn(day, rows, 1)
	case act == actZoomIn, act == actZoomOut:
		if !c.zoomSet {
			c.zoomIdx, c.center = m.clonesFit(day, rows)
			c.zoomSet = true
		}
		step := 1
		if act == actZoomIn {
			step = -1
		}
		c.zoomIdx = clampMove(c.zoomIdx, step, len(clonesSpans))
		m.showTurn(day, rows)
	case act == actOpen:
		m.toggleFinished(rows)
	}
	return nil
}

func (m *Model) stepTurn(day int, rows []laneRow, delta int) {
	r, _, ok := m.selectedLaneRow(rows)
	if !ok || r.kind != rowLane {
		return
	}
	n := len(r.lane.turns)
	if m.clones.turnSel < 0 || m.clones.turnSel >= n {
		m.clones.turnSel = n - 1
	}
	m.clones.turnSel = clampMove(m.clones.turnSel, delta, n)
	m.showTurn(day, rows)
}

func (m *Model) showTurn(day int, rows []laneRow) {
	c := &m.clones
	r, _, ok := m.selectedLaneRow(rows)
	if !c.zoomSet || !ok || r.kind != rowLane || len(r.lane.turns) == 0 {
		return
	}
	i := c.turnSel
	if i < 0 || i >= len(r.lane.turns) {
		i = len(r.lane.turns) - 1
	}
	at := minuteOf(r.lane.turns[i].Started, dayStart(now()).AddDate(0, 0, -day))
	if t0, span := m.clonesAxis(day, rows); at < t0 || at >= t0+span {
		c.center = at
	}
}

func (m *Model) toggleFinished(rows []laneRow) {
	c := &m.clones
	r, _, ok := m.selectedLaneRow(rows)
	switch {
	case !ok || r.group == nil:
	case r.kind == rowFolded:
		if c.unfolded == nil {
			c.unfolded = map[string]bool{}
		}
		c.unfolded[r.group.mission] = true
	case c.unfolded[r.group.mission]:
		delete(c.unfolded, r.group.mission)
		c.cursor = 0
	}
}

func (m *Model) openLaneAgent() tea.Cmd {
	day, on := m.clonesDay()
	if !on {
		m.flash = "pick a day first: enter opens its lanes"
		return nil
	}
	r, _, ok := m.selectedLaneRow(m.laneRows(day))
	if !ok || r.kind != rowLane {
		m.flash = "select a lane; o opens its agent in Rex"
		return nil
	}
	if l := r.lane; l.mission == "" && l.thread != 0 {
		m.flash = "opening " + l.actor + "'s thread…"
		ctx, st, actor, thread := m.ctx, m.store, l.actor, l.thread
		return func() tea.Msg {
			msgs, err := st.Read(ctx, bus.ReadFilter{Thread: thread})
			return laneThreadMsg{actor, thread, msgs, err}
		}
	}
	if m.agents == nil {
		m.flash = "this holotable has no mission ledger to open agents from"
		return nil
	}
	t := AgentTarget{Author: r.lane.actor}
	m.flash = "opening " + t.who() + "…"
	agents, actor := m.agents, m.actor
	return func() tea.Msg {
		res, err := agents.Open(t, actor)
		return agentOpenedMsg{res, err}
	}
}

func (m *Model) laneColor(actor string) color.Color {
	_, role, _, _ := RoleBadge(actor)
	return m.roleColor(actor, role)
}

func usd(v float64) string {
	if v >= 100 {
		return fmt.Sprintf("$%.0f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

func (l *lane) cost() string {
	if l.priced == 0 {
		return "-"
	}
	s := usd(l.usd)
	if l.unpriced > 0 {
		s += "+"
	}
	return s
}

func tokenCount(n int64) string {
	switch {
	case n >= 10_000_000:
		return fmt.Sprintf("%.0fM", float64(n)/1e6)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

func agentSpan(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if h := int(d.Hours()); h > 0 {
		return fmt.Sprintf("%dh%02dm", h, int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}

func (m *Model) groupTitle(g *laneGroup) string {
	if g.mission == "" {
		return m.pal.fg(m.pal.bright).Bold(true).Render("dispatch") + m.pal.fg(m.pal.muted).Render(" outside a mission")
	}
	return m.pal.fg(m.pal.bright).Bold(true).Render(g.mission)
}

func (m *Model) clonesLines(w int) ([]string, []int, int, int) {
	muted := m.pal.fg(m.pal.muted)
	if m.clones.src == nil {
		return []string{fit(" "+muted.Render("This holotable has no usage store; mission dispatch and holotable record turns."), w)}, nil, 0, 1
	}
	if m.clones.err != nil && !m.clones.loaded {
		return []string{fit(" "+m.pal.fg(m.pal.alert).Render("✗ "+m.clones.err.Error()), w)}, nil, 0, 1
	}
	if !m.clones.loaded {
		return []string{fit(" "+muted.Render("Loading…"), w)}, nil, 0, 1
	}
	day, on := m.clonesDay()
	if !on {
		lines := m.gridLines(w)
		starts := make([]int, len(m.gridAgents()))
		for i := range starts {
			starts[i] = len(lines) - len(starts) + i
		}
		return lines, starts, 0, 1
	}
	return m.laneLines(w, day)
}

func (m *Model) clonesSummary(ls []*lane, w int) string {
	var cost float64
	var toks int64
	var agent time.Duration
	running, burn, unpriced := 0, 0.0, 0
	for _, l := range ls {
		cost += l.usd
		unpriced += l.unpriced
		agent += l.agentTime()
		for _, t := range l.turns {
			toks += t.Tokens()
		}
		if l.open {
			running++
			burn += l.burn(now())
		}
	}
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	s := " " + m.pal.fg(m.pal.bright).Bold(true).Render(usd(cost))
	if unpriced > 0 {
		s += muted.Render(fmt.Sprintf(" +%d unpriced turns", unpriced))
	}
	s += muted.Render(" · ") + text.Render(tokenCount(toks)) + muted.Render(" tokens · ") + text.Render(agentSpan(agent)) + muted.Render(" agent time")
	if running > 0 {
		s += muted.Render(" · ") + m.pal.fg(m.pal.accent).Render(fmt.Sprintf("● %d running ▲%s/h", running, usd(burn)))
	}
	return fit(s, w)
}

func (m *Model) laneLines(w, dayAgo int) ([]string, []int, int, int) {
	muted, faint := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.faint)
	rows := m.laneRows(dayAgo)
	if len(rows) == 0 {
		empty := "No agent turns recorded today. w switches to 7 days."
		if dayAgo > 0 {
			empty = "No agent turns recorded on " + dayStart(now()).AddDate(0, 0, -dayAgo).Format("Mon 02 Jan") + " · esc back to the grid"
		}
		return []string{m.clonesSummary(nil, w), "", fit(" "+muted.Render(empty), w)}, nil, 0, 1
	}
	sel, selIdx, _ := m.selectedLaneRow(rows)
	phone := w < 70
	nameW, rightW := 26, 16
	if phone {
		nameW, rightW = 13, 7
	}
	axisW := max(10, w-nameW-rightW-2)
	t0, spanMin := m.clonesAxis(dayAgo, rows)
	t1 := t0 + spanMin
	day := dayStart(now()).AddDate(0, 0, -dayAgo)
	x := func(min int) int { return (min - t0) * axisW / spanMin }
	nowX := -1
	if n := minuteOf(now(), day); dayAgo == 0 && n >= t0 && n <= t1 {
		nowX = x(n)
	}
	var all []*lane
	for _, r := range rows {
		if r.kind == rowLane {
			all = append(all, r.lane)
		}
		all = append(all, r.done...)
	}
	lines := []string{m.clonesSummary(all, w), ""}
	label := "today"
	if dayAgo > 0 {
		label = day.Format("Mon 02 Jan") + muted.Render(" · esc back to the grid")
	}
	head := " " + m.pal.fg(m.pal.bright).Bold(true).Render(label) + muted.Render(fmt.Sprintf("  %02d:%02d–%02d:%02d", (t0/60+24)%24, (t0%60+60)%60, (t1/60)%24, t1%60))
	lines = append(lines, fit(head, w))
	lines = append(lines, fit(strings.Repeat(" ", nameW+1)+m.axisTicks(t0, t1, axisW, x, nowX), w))
	lines = append(lines, fit(" "+padRight(muted.Render("spend rate"), nameW)+m.spendRate(all, axisW, x, day, nowX), w))
	lines = append(lines, m.pal.fg(m.pal.line).Render(strings.Repeat("─", w)))
	start, end := len(lines), len(lines)+1
	var starts []int
	for i, r := range rows {
		if r.kind != rowGroup {
			starts = append(starts, len(lines))
		}
		switch r.kind {
		case rowGroup:
			var cost float64
			var agent time.Duration
			burn := 0.0
			lo, hi := -1, -1
			for _, l := range r.group.lanes {
				cost += l.usd
				agent += l.agentTime()
				burn += l.burn(now())
				s, e := x(minuteOf(l.start, day)), x(minuteOf(l.end, day))
				if lo < 0 || s < lo {
					lo = s
				}
				hi = max(hi, e)
			}
			lo, hi = max(0, lo), min(axisW, hi)
			track := ""
			if hi > lo+1 {
				track = strings.Repeat(" ", lo) + faint.Render("╶"+strings.Repeat("─", hi-lo-2)+"╴")
				if burn > 0 && !phone && hi+12 < axisW {
					track += " " + m.pal.fg(m.pal.accent).Render("▲"+usd(burn)+"/h")
				}
			}
			right := padLeft(m.pal.fg(m.pal.text).Render(agentSpan(agent)), 7) + padLeft(m.pal.fg(m.pal.bright).Bold(true).Render(usd(cost)), 9)
			if phone {
				right = padLeft(m.pal.fg(m.pal.bright).Bold(true).Render(usd(cost)), rightW)
				lines = append(lines, fit(" "+padRight(m.groupTitle(r.group), nameW+axisW)+right, w))
				continue
			}
			lines = append(lines, fit(" "+padRight(m.groupTitle(r.group), nameW)+padRight(track, axisW)+right, w))
		case rowLane:
			isSel := i == selIdx
			if isSel {
				start = len(lines)
			}
			lines = append(lines, m.laneLine(r.lane, isSel, nameW, axisW, rightW, x, day, nowX, phone))
			if isSel {
				lines = append(lines, m.laneDetail(r.lane, w, phone)...)
				end = len(lines)
			}
		case rowFolded:
			isSel := i == selIdx
			if isSel {
				start = len(lines)
			}
			cells := []rune(strings.Repeat(" ", axisW))
			var agent time.Duration
			var cost float64
			for _, l := range r.done {
				s, e := x(minuteOf(l.start, day)), x(minuteOf(l.end, day))
				for c := max(0, s); c <= min(axisW-1, max(s, e-1)); c++ {
					cells[c] = '▬'
				}
				agent += l.agentTime()
				cost += l.usd
			}
			mark := " "
			if isSel {
				mark = m.pal.fg(m.pal.frameFocus).Render("▌")
			}
			right := padLeft(muted.Render(agentSpan(agent)), 7) + padLeft(m.pal.fg(m.pal.text).Render(usd(cost)), 9)
			if phone {
				right = padLeft(m.pal.fg(m.pal.text).Render(usd(cost)), rightW)
			}
			lines = append(lines, fit(mark+padRight(muted.Render(fmt.Sprintf("  ✓ %d done", len(r.done)))+faint.Render(" ⏎"), nameW)+m.pal.fg(m.pal.grey2).Render(string(cells))+right, w))
			if isSel {
				how := " · enter unfolds and folds them"
				if phone {
					how = ""
				}
				lines = append(lines, fit("   "+muted.Render(fmt.Sprintf("%d finished sessions folded%s", len(r.done), how)), w))
				end = len(lines)
			}
		}
	}
	_ = sel
	return lines, starts, start, end
}

func (m *Model) axisTicks(t0, t1, axisW int, x func(int) int, nowX int) string {
	spanMin := t1 - t0
	step := 60
	switch {
	case spanMin <= 60:
		step = 15
	case spanMin <= 180:
		step = 30
	case spanMin > 480:
		step = 120
	}
	if axisW < 50 {
		step = max(step, 60)
	}
	ticks := []rune(strings.Repeat(" ", axisW))
	last := -2
	for t := (t0/step + 1) * step; t < t1; t += step {
		p := x(t)
		lbl := fmt.Sprintf("%02d:%02d", (t/60)%24, t%60)
		if t%60 != 0 {
			lbl = fmt.Sprintf(":%02d", t%60)
		}
		if p <= last+1 || p+len(lbl) > axisW || nowX >= 0 && p+len(lbl) > nowX-2 && p < nowX+4 {
			continue
		}
		last = p + len(lbl)
		for i, r := range lbl {
			ticks[p+i] = r
		}
	}
	out := m.pal.fg(m.pal.muted).Render(string(ticks))
	if nowX >= 0 && nowX < axisW {
		pre := string(ticks[:nowX])
		post := ""
		if nowX+3 < axisW {
			post = string(ticks[nowX+3:])
		}
		out = m.pal.fg(m.pal.muted).Render(pre) + m.pal.fg(m.pal.insert).Render(string([]rune("now")[:min(3, axisW-nowX)])) + m.pal.fg(m.pal.muted).Render(post)
	}
	return out
}

func (m *Model) spendRate(ls []*lane, axisW int, x func(int) int, day time.Time, nowX int) string {
	buckets := make([]float64, axisW)
	for _, l := range ls {
		for _, t := range l.turns {
			p := m.clones.rates.Price(t)
			s, e := x(minuteOf(t.Started, day)), x(minuteOf(t.Ended, day))
			for c := max(0, s); c <= min(axisW-1, e); c++ {
				buckets[c] += p.USD / float64(e-s+1)
			}
		}
	}
	hi := 0.0
	for _, b := range buckets {
		hi = max(hi, b)
	}
	runes := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	for c, v := range buckets {
		if hi == 0 || nowX >= 0 && c > nowX {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(runes[int(v/hi*float64(len(runes)-1))])
	}
	return m.pal.fg(m.pal.insert).Render(b.String())
}

func (m *Model) laneLine(l *lane, isSel bool, nameW, axisW, rightW int, x func(int) int, day time.Time, nowX int, phone bool) string {
	col := m.laneColor(l.actor)
	name := "  " + m.badge(l.actor)
	if !phone && l.step != "" {
		name += " " + m.pal.fg(m.pal.muted).Render(l.step)
	}
	if phone {
		name = " " + m.badge(l.actor)
	}
	type cell struct {
		ch string
		st *lg.Style
	}
	faint, accent, insert := m.pal.fg(m.pal.faint), m.pal.fg(m.pal.accent), m.pal.fg(m.pal.insert)
	fill := lg.NewStyle().Background(col).Foreground(m.pal.pillText).Bold(l.open)
	hot := lg.NewStyle().Background(m.pal.bright).Foreground(m.pal.pillText).Bold(true)
	cells := make([]cell, axisW)
	for i := range cells {
		cells[i] = cell{" ", nil}
	}
	ls, le := x(minuteOf(l.start, day)), x(minuteOf(l.end, day))
	for c := max(0, ls); c < min(axisW, le); c++ {
		cells[c] = cell{"─", &faint}
	}
	turnSel := m.clones.turnSel
	if turnSel < 0 || turnSel >= len(l.turns) {
		turnSel = len(l.turns) - 1
	}
	for i, t := range l.turns {
		s, e := x(minuteOf(t.Started, day)), x(minuteOf(t.Ended, day))
		e = max(e, s+1)
		st := &fill
		if isSel && i == turnSel {
			st = &hot
		}
		for c := max(0, s); c < min(axisW, e); c++ {
			ch := " "
			if c == s && i > 0 {
				ch = "▏"
			}
			cells[c] = cell{ch, st}
		}
	}
	label := " " + l.cost()
	if !phone && l.open {
		label += " ▲" + usd(l.burn(now())) + "/h"
	}
	if lr := []rune(label); ls >= 0 && le-ls > len(lr)+1 {
		for i, r := range lr {
			if c := ls + i; c >= 0 && c < axisW {
				st := &fill
				if cells[c].st == &hot {
					st = &hot
				}
				cells[c] = cell{string(r), st}
			}
		}
	}
	switch {
	case ls >= axisW:
		cells[axisW-1] = cell{"▸", &faint}
	case le <= 0:
		cells[0] = cell{"◂", &faint}
	}
	if l.open && le >= 0 && le < axisW {
		cells[le] = cell{"▶", &accent}
	}
	if nowX >= 0 && nowX < axisW && cells[nowX].st == nil {
		cells[nowX] = cell{"┆", &insert}
	}
	var bar strings.Builder
	for _, c := range cells {
		if c.st == nil {
			bar.WriteString(c.ch)
		} else {
			bar.WriteString(c.st.Render(c.ch))
		}
	}
	right := padLeft(m.pal.fg(m.pal.text).Render(agentSpan(l.agentTime())), 7) + padLeft(m.pal.fg(m.pal.text).Render(l.cost()), 9)
	if phone {
		right = padLeft(m.pal.fg(m.pal.text).Render(l.cost()), rightW)
	}
	mark := " "
	if isSel {
		mark = m.pal.fg(m.pal.frameFocus).Render("▌")
	}
	return mark + padRight(name, nameW) + bar.String() + right
}

func (m *Model) laneDetail(l *lane, w int, phone bool) []string {
	muted, text, bright := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text), m.pal.fg(m.pal.bright).Bold(true)
	where := l.mission
	if l.step != "" {
		where += " › " + l.step
	}
	if where == "" && l.thread != 0 {
		where = fmt.Sprintf("thread #%d", l.thread)
	}
	end := l.end.Format("15:04")
	if l.open {
		end = "now"
	}
	var in, out, cr, cw int64
	noCW := false
	for _, t := range l.turns {
		in, out, cr, cw = in+t.Input, out+t.Output, cr+t.CacheRead, cw+t.CacheWrite
		noCW = noCW || t.NoCacheWrite
	}
	cws := tokenCount(cw)
	if noCW && cw == 0 {
		cws = "-"
	}
	i := m.clones.turnSel
	if i < 0 || i >= len(l.turns) {
		i = len(l.turns) - 1
	}
	t := l.turns[i]
	tend := t.Ended.Format("15:04")
	if t.Open {
		tend = "now"
	}
	price := m.clones.rates.Price(t)
	tcost := "-"
	if price.Basis != spend.Unpriced {
		tcost = usd(price.USD)
	}
	machine := l.machine
	if machine == "" {
		machine = "?"
	}
	out1 := "   " + text.Render(where) + muted.Render("  "+l.start.Format("15:04")+" → "+end)
	out2 := "   " + muted.Render(l.harness+" · "+l.model+" · "+machine+" · session "+l.session)
	out3 := "   " + muted.Render("in ") + text.Render(tokenCount(in)) + muted.Render("  out ") + text.Render(tokenCount(out)) +
		muted.Render("  cache read ") + text.Render(tokenCount(cr)) + muted.Render("  cache write ") + text.Render(cws)
	out4 := "   " + bright.Render(fmt.Sprintf("turn %d/%d", i+1, len(l.turns))) + muted.Render("  "+t.Started.Format("15:04")+" → "+tend+"  ") +
		text.Render(t.Prompt) + muted.Render("  ") + bright.Render(tcost)
	if phone {
		out2 = "   " + muted.Render(l.harness+" · "+machine)
		out4 = "   " + bright.Render(fmt.Sprintf("turn %d/%d", i+1, len(l.turns))) + "  " + bright.Render(tcost) + muted.Render("  "+t.Prompt)
	}
	open := " open in Rex"
	if l.mission == "" && l.thread != 0 {
		open = " open its thread"
	}
	keys := "   " + m.pal.fg(m.pal.insert).Render("h l") + muted.Render(" turns   ") + m.pal.fg(m.pal.insert).Render("o") + muted.Render(open)
	if m.phone() {
		return []string{fit(out1, w), fit(out2, w), fit(out3, w), fit(out4, w)}
	}
	return []string{fit(out1, w), fit(out2, w), fit(out3, w), fit(out4, w), fit(keys, w)}
}

func (m *Model) gridAgents() []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range m.lanes() {
		if !seen[l.actor] {
			seen[l.actor] = true
			out = append(out, l.actor)
		}
	}
	slices.Sort(out)
	return out
}

func (m *Model) gridLines(w int) []string {
	muted := m.pal.fg(m.pal.muted)
	agents := m.gridAgents()
	today := dayStart(now())
	type cell struct {
		usd float64
		n   int
	}
	cells := map[string][]cell{}
	for _, a := range agents {
		cells[a] = make([]cell, clonesDays)
	}
	hi := 0.0
	all := m.lanes()
	for _, l := range all {
		d := clonesDays - 1 - int(today.Sub(dayStart(l.start)).Hours()/24)
		if d < 0 || d >= clonesDays {
			continue
		}
		c := &cells[l.actor][d]
		c.usd += l.usd
		c.n++
		hi = max(hi, c.usd)
	}
	lines := []string{m.clonesSummary(all, w), "", fit(" "+m.pal.fg(m.pal.bright).Bold(true).Render("Spend by agent and day")+muted.Render("  darker is more"+m.keyHint(" · h l day · j k agent · enter opens the day")), w), ""}
	if len(agents) == 0 {
		return append(lines, fit(" "+muted.Render("No agent turns recorded in this window."), w))
	}
	nameW, cw := m.gridCols(w)
	hdr := " " + padRight("", nameW)
	for d := range clonesDays {
		lbl := today.AddDate(0, 0, d-(clonesDays-1)).Format("Mon 02")
		if d == clonesDays-1 {
			lbl = "today"
		}
		if m.phone() {
			lbl = lbl[:3]
			if d == clonesDays-1 {
				lbl = "now"
			}
		}
		st := muted
		if d == m.clones.gx {
			st = m.pal.fg(m.pal.bright).Bold(true)
		}
		hdr += padRight(st.Render(" "+lbl), cw)
	}
	lines = append(lines, fit(hdr+m.keyHint(padLeft(muted.Render("TOTAL"), 9)), w))
	m.clones.gy = min(m.clones.gy, len(agents)-1)
	for y, a := range agents {
		l := " " + padRight(m.badge(a), nameW)
		tot := 0.0
		for d, c := range cells[a] {
			tot += c.usd
			txt := " ·"
			if c.n > 0 {
				txt = fmt.Sprintf(" %s ×%d", usd(c.usd), c.n)
			}
			if m.phone() && c.n > 0 {
				txt = fmt.Sprintf(" $%.0f", c.usd)
			}
			body := padRight(txt, cw-1)
			switch {
			case d == m.clones.gx && y == m.clones.gy:
				l += lg.NewStyle().Background(m.pal.frameFocus).Foreground(m.pal.pillText).Bold(true).Render(body) + " "
			case c.n == 0:
				l += muted.Render(body) + " "
			default:
				shade := m.pal.selDim
				if hi > 0 && c.usd/hi > 0.5 {
					shade = m.pal.selBg
				}
				l += lg.NewStyle().Background(shade).Foreground(m.pal.bright).Render(body) + " "
			}
		}
		lines = append(lines, fit(l+m.keyHint(padLeft(m.pal.fg(m.pal.bright).Bold(true).Render(usd(tot)), 9)), w))
	}
	return lines
}

func padRight(s string, n int) string {
	if lg.Width(s) > n {
		return ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", n-lg.Width(s))
}

func padLeft(s string, n int) string {
	if lg.Width(s) > n {
		return ansi.Truncate(s, n, "…")
	}
	return strings.Repeat(" ", n-lg.Width(s)) + s
}
