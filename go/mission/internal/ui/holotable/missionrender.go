package holotable

import (
	"cmp"
	"fmt"
	"image/color"
	"slices"
	"strings"

	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/app/trackersync"
	"mission.local/prototype/internal/domain/mission"
)

var laneNames = map[MissionLane]string{LaneCall: "YOUR CALL", LaneRunning: "RUNNING", LaneReady: "READY", LaneDone: "DONE"}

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

func (m *Model) stepIcon(s MissionStep) string {
	switch {
	case s.Live:
		return m.pal.fg(m.pal.stateClaimed).Render("◉")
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

func (m *Model) stepDots(c MissionCard) string {
	var b strings.Builder
	for _, s := range c.Steps {
		b.WriteString(m.stepIcon(s))
		for _, g := range c.Gates {
			if g.After == s.ID {
				b.WriteString(m.gateIcon(g))
			}
		}
	}
	return b.String()
}

func (m *Model) progressBar(c MissionCard, n int) string {
	done := 0
	for _, s := range c.Steps {
		if s.Status == "passed" {
			done++
		}
	}
	f := 0
	if len(c.Steps) > 0 {
		f = done * n / len(c.Steps)
	}
	return m.pal.fg(m.pal.accent).Render(strings.Repeat("▰", f)) + m.pal.fg(m.pal.faint).Render(strings.Repeat("▱", n-f)) +
		m.pal.fg(m.pal.muted).Render(fmt.Sprintf(" %d/%d", done, len(c.Steps)))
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
	if s.Live && s.Running == "" {
		return m.pal.fg(m.pal.stateClaimed).Render("model not recorded")
	}
	if s.Running != "" {
		run := m.pal.fg(m.pal.stateClaimed).Render(s.Running)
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
	l = append(l, right(m.progressBar(c, 8), m.ticketText(c), in))
	cur, ok := m.currentStep(c)
	switch c.Lane {
	case LaneCall:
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
		live := slices.DeleteFunc(slices.Clone(c.Steps), func(s MissionStep) bool { return !s.Live })
		if len(live) == 0 && ok {
			live = append(live, cur)
		}
		for _, s := range live {
			l = append(l, m.stepIcon(s)+" "+muted.Render(s.ID+" ")+m.runsOn(s)+muted.Render(fmt.Sprintf(" %d/%d", len(s.Attempts), s.Budget)))
			if len(s.Checks) > 0 {
				var dots string
				for _, ch := range s.Checks {
					dots += m.verdictMark(ch.Verdict)
				}
				l = append(l, dots+muted.Render(" verifiers"))
			}
		}
	case LaneReady:
		if mission.MissionStatus(c.Status) == mission.StatusStopped {
			l = append(l, m.pal.fg(m.pal.stateBlocked).Render("■ stopped"))
		} else if ok {
			l = append(l, m.pal.fg(m.pal.stateReady).Render("○ ")+muted.Render(cur.ID+" ")+m.pal.fg(m.pal.text).Render(cur.Harness+" · "+cmp.Or(cur.Model, "default")))
		}
	case LaneDone:
		l = append(l, muted.Render(c.Status))
	}
	if n := len(pendingEdits(c)); n > 0 {
		l = append(l, m.pal.fg(m.pal.stateClaimed).Render("● "+plural(n, "edit", "edits")+" to review"))
	}
	return l
}

func (m *Model) missionCard(c MissionCard, w int, selected bool) []string {
	body := m.cardLines(c, w-4)
	return strings.Split(m.box(w, len(body)+2, "", strings.Join(body, "\n"), selected), "\n")
}

func (m *Model) missionHeader(w int) []string {
	es := m.pal.fg(m.frameColor(false))
	row := func(s string) string { return es.Render("│") + fit(s, w-2) + es.Render("│") }
	scope := m.pal.fg(m.pal.bright).Render(cmp.Or(m.msn.repo, "all repos"))
	if m.msn.repo != "" && !m.msn.all {
		scope += m.pal.fg(m.pal.muted).Render("  ⇠ follows this tab's repo")
	} else if m.msn.all {
		scope = m.pal.fg(m.pal.bright).Render("all repos")
	}
	title := " " + m.titleStyle(true).Render("missions") + "  " + scope
	behind := m.behindLines(m.shownMissions())
	var counts []string
	for _, l := range missionLanes {
		counts = append(counts, m.laneMark(l)+" "+m.pal.fg(m.pal.text).Render(strings.ToLower(laneNames[l]))+" "+m.pal.fg(m.pal.faint).Render(fmt.Sprint(len(m.laneCards(l)))))
	}
	lines := []string{m.edge(w, "╭", "╮", false), row(title)}
	for _, l := range behind {
		lines = append(lines, row(" "+l))
	}
	lines = append(lines, m.edge(w, "├", "┤", false), row(" "+strings.Join(counts, m.pal.fg(m.pal.faint).Render(" │ "))))
	return append(lines, m.bottomEdgeAt(w, w, m.notice(), false))
}

func (m *Model) behindLines(cards []MissionCard) []string {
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
		line := m.pal.fg(m.pal.alert).Render("⇡ " + t + " is behind by " + trackersync.Writes(writes[t]))
		if cause[t] != "" {
			line += m.pal.fg(m.pal.muted).Render(" · " + strings.Join(strings.Fields(cause[t]), " "))
		}
		out = append(out, line)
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

func (m *Model) missionBoard(w, h int) []string {
	out := m.missionHeader(w)
	if !m.msn.loaded {
		return pad(append(out, fit(" "+m.pal.fg(m.pal.muted).Render("Loading…"), w)), w, h)
	}
	if len(m.shownMissions()) == 0 {
		empty := "No missions in " + cmp.Or(m.msn.repo, "any repo") + "."
		if m.msn.repo != "" && !m.msn.all {
			empty += " a shows every repo."
		}
		return pad(append(out, fit(" "+m.pal.fg(m.pal.muted).Render(empty), w)), w, h)
	}
	cw := w / len(missionLanes)
	rows := h - len(out) - 1
	var cols [][]string
	for _, l := range missionLanes {
		col := []string{fit(" "+m.laneMark(l)+" "+m.pal.fg(m.pal.muted).Render(laneNames[l]+fmt.Sprintf(" %d", len(m.laneCards(l)))), cw), ""}
		for _, c := range m.laneCards(l) {
			col = append(col, m.missionCard(c, cw-1, c.Handle == m.msn.sel)...)
		}
		cols = append(cols, pad(col, cw, rows))
	}
	for i := 0; i < rows; i++ {
		row := ""
		for _, col := range cols {
			row += fit(col[i], cw)
		}
		out = append(out, fit(row, w))
	}
	sel, _, _ := m.selectedCard()
	foot := m.keyHints(append([]string{"h/j/k/l", "move", "↵", "open", "a", "all repos", "n", "new"}, m.lifecycleHints(sel)...)...)
	if m.msn.note != nil {
		foot = m.filter.View()
	}
	out = append(out, fit(" "+foot, w))
	return pad(out, w, h)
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
	case mission.StatusStopped, mission.StatusFailed, mission.StatusCanceled:
		name = strings.ToUpper(c.Status)
	}
	return m.pill(m.missionLaneColor(c.Lane), m.pal.pillText, true, name)
}

func (m *Model) missionPage(c MissionCard, w, h int) []string {
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	in := w - 4
	head := []string{
		right(m.lanePill(c)+"  "+m.titleStyle(true).Render(c.Title), m.ticketText(c), in),
		muted.Render(c.Handle) + muted.Render("  ·  ") + m.stepDots(c),
	}
	if c.Captain != "" {
		head[1] += muted.Render("  ·  captain ") + m.pal.fg(m.pal.roleCaptain).Render(c.Captain)
	}
	head = append(head, "")
	for i, l := range wrapWords(c.Goal, in-7) {
		lead := muted.Render("goal   ")
		if i > 0 {
			lead = "       "
		}
		head = append(head, lead+text.Render(l))
	}
	for _, l := range m.behindLines([]MissionCard{c}) {
		head = append(head, fit(l, in))
	}
	head = append(head, m.missionTabs(c), m.pal.fg(m.pal.line).Render(strings.Repeat("─", in)))
	room := h - 2 - len(head)
	var body []string
	if m.msn.edits {
		body = m.editThread(c, in, h-3-len(head))
	} else if m.phone() {
		body = append(m.conflictLines(c, in), m.stepList(c, in)...)
		body = append(body, "")
		body = append(body, m.inspector(c, in)...)
	} else {
		lw := min(60, in/2)
		left, right := pad(m.stepList(c, lw-2), lw, room), append(m.conflictLines(c, in-lw), m.inspector(c, in-lw)...)
		for i := range left {
			r := ""
			if i < len(right) {
				r = right[i]
			}
			body = append(body, fit(left[i], lw)+fit(r, in-lw))
		}
	}
	lines := append(head, body...)
	keys, life := []string{"j/k", "step", "m", "model", "E", "edits", "esc", "board"}, m.lifecycleHints(c)
	if m.phone() {
		keys, life = life, keys
	}
	foot := m.keyHints(append(keys, life...)...)
	if m.msn.edits {
		foot = m.editHints(c)
	}
	if m.msn.pick != nil {
		foot = m.keyHints("tab", "trooper/judge", "h/l", "harness", "j/k", "model", "↵", "save", "esc", "cancel")
	}
	if n := m.notice(); n != "" && m.msn.pick == nil {
		foot = n + "  " + foot
	}
	if m.msn.note != nil {
		foot = m.filter.View()
	}
	box := strings.Split(m.box(w, h-1, "", strings.Join(lines, "\n"), true), "\n")
	return append(box, fit(" "+foot, w))
}

func (m *Model) stepList(c MissionCard, w int) []string {
	muted := m.pal.fg(m.pal.muted)
	rail, rw := stepRail(c.Steps)
	var out []string
	for i, s := range c.Steps {
		if rail[i].join != "" {
			out = append(out, fit(muted.Render(rail[i].join), w))
		}
		lanes := m.railCells(rail[i], rw, "")
		var dots string
		for _, ch := range s.Checks {
			dots += m.verdictMark(ch.Verdict)
		}
		r1 := right(m.railCells(rail[i], rw, m.stepIcon(s))+" "+muted.Render(s.ID)+" "+m.pal.fg(m.pal.bright).Render(s.Title), dots, w)
		r2 := lanes + "    " + muted.Render(s.Harness+" · ") + m.runsOn(s)
		if i == m.msn.step {
			r1, r2 = paint(r1, w, m.pal.selBg), paint(r2, w, m.pal.selBg)
		}
		if m.phone() {
			out = append(out, fit(r1, w))
		} else {
			out = append(out, fit(r1, w), fit(r2, w))
		}
		for _, g := range c.Gates {
			if g.After == s.ID {
				out = append(out, fit(lanes+" "+m.gateIcon(g)+" "+m.pal.fg(m.pal.stateBlocked).Render(g.ID)+" "+m.gateWord(g), w))
			}
		}
	}
	return out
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

func (m *Model) inspector(c MissionCard, w int) []string {
	if len(c.Steps) == 0 {
		return []string{m.pal.fg(m.pal.muted).Render("This mission has no steps yet.")}
	}
	s := c.Steps[m.msn.step]
	muted, text, bright := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text), m.pal.fg(m.pal.bright)
	out := []string{m.titleStyle(true).Render(s.ID+" · "+s.Title) + "  " + muted.Render(s.Status), ""}
	out = append(out, m.needsLines(c, s, w)...)
	if p := m.msn.pick; p != nil {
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
	out = append(out, inspectorHead(m, "runs on")+muted.Render("   m to change"))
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
	case s.Live && s.Running == "":
		tr += muted.Render("the running attempt recorded no model")
	case s.Live && s.Model != "" && s.Model != s.Running:
		tr += m.pal.fg(m.pal.stateClaimed).Render(s.Running) + muted.Render(" now ") + m.pal.fg(m.pal.stateBlocked).Render("↻ ") + bright.Render(s.Model) + muted.Render(" next")
	case s.Live:
		tr += m.pal.fg(m.pal.stateClaimed).Render(s.Running) + muted.Render(" now")
	default:
		tr += text.Render(cmp.Or(s.Model, "default"))
	}
	out = append(out, tr, bright.Render("judge    ")+muted.Render(judgeHarnesses[0]+" · ")+text.Render(cmp.Or(s.Judge, "default")))
	if len(s.Checks) > 0 {
		out = append(out, "", inspectorHead(m, "verifiers"))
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
				mark = m.pal.fg(m.pal.stateClaimed).Render("◉ running")
			case a.Status == "succeeded":
				mark = m.pal.fg(m.pal.stateReady).Render("✓")
			case a.Status == "failed":
				mark = m.pal.fg(m.pal.alert).Render("✗ failed")
			}
			row := muted.Render(fmt.Sprintf("#%d  ", n+1)) + text.Render(cmp.Or(a.Model, "model not recorded")) + "  " + mark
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

func (m *Model) missionsPane(w, h int) []string {
	if c, ok := m.openMission(); ok {
		return m.missionPage(c, w, h)
	}
	if m.phone() {
		return m.phoneBoard(w, h)
	}
	return m.missionBoard(w, h)
}

func (m *Model) phoneBoard(w, h int) []string {
	out := m.missionHeader(w)
	if !m.msn.loaded {
		return pad(append(out, fit(" "+m.pal.fg(m.pal.muted).Render("Loading…"), w)), w, h)
	}
	var cards []string
	selAt := 0
	for _, l := range missionLanes {
		lane := m.laneCards(l)
		if len(lane) == 0 {
			continue
		}
		cards = append(cards, fit(" "+m.laneMark(l)+" "+m.pal.fg(m.pal.muted).Render(laneNames[l]), w))
		for _, c := range lane {
			if c.Handle == m.msn.sel {
				selAt = len(cards)
			}
			cards = append(cards, m.missionCard(c, w, c.Handle == m.msn.sel)...)
		}
	}
	room := h - len(out)
	start := max(0, min(selAt-1, len(cards)-room))
	return pad(append(out, cards[start:]...), w, h)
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
