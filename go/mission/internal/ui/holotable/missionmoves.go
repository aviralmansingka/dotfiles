package holotable

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/harmonica"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/domain/mission"
)

const (
	newsFor     = 10 * time.Minute
	peekLeast   = 7
	missionBarH = 3
)

var (
	gliding = harmonica.NewSpring(harmonica.FPS(frameRate), 7, 1)
	glowing = harmonica.NewSpring(harmonica.FPS(frameRate), 5, 1)
)

type missionNews struct {
	text string
	at   time.Time
}

type cardSpot struct{ x, y int }

type cardMove struct {
	glow, glide spring
	from        cardSpot
	lane        MissionLane
}

type typedLine struct {
	spring
	text string
}

func (m *Model) typedOut(key, text string, w int) string {
	t := m.motion.typed[key]
	if t == nil {
		t = &typedLine{text: text}
		t.aim(true, true)
		m.motion.typed[key] = t
	}
	if t.text != text {
		t.text, t.pos, t.vel, t.k = text, 0, 0, &gliding
		t.aim(true, m.motion.off)
	}
	shown := []rune(ansi.Truncate(text, w, "…"))
	n := eased(t.pos, len(shown))
	out := m.pal.fg(m.pal.text).Render(string(shown[:n]))
	if n < len(shown) {
		out += m.pal.fg(m.pal.insert).Render("▌")
	}
	return out
}

func (m *Model) litStops(c MissionCard, n int) int {
	if mv := m.motion.cards[c.Handle]; mv != nil && mv.glow.moving() {
		return eased(mv.glow.pos, n)
	}
	return n
}

func (m *Model) stepCards() {
	spots := map[string]cardSpot(nil)
	for handle, mv := range m.motion.cards {
		switch {
		case mv.glow.moving() || mv.glide.moving():
		case mv.lane != "":
			if spots == nil {
				spots = m.cardSpots()
			}
			if from, ok := spots[handle]; ok {
				mv.from, mv.glide = from, spring{to: 1, k: &gliding}
			}
			i := slices.IndexFunc(m.msn.cards, func(c MissionCard) bool { return c.Handle == handle })
			if i >= 0 {
				m.msn.cards[i].Lane = mv.lane
			}
			mv.lane = ""
			m.keepMissionSel()
			m.rebuildSide()
		default:
			delete(m.motion.cards, handle)
		}
	}
}

func (m *Model) cardSpots() map[string]cardSpot {
	if !m.msn.loaded || !m.onMissions() || m.msn.open != "" {
		return nil
	}
	side, _, _ := m.columns()
	w, h := m.width-side, m.height
	if m.missionBar() != nil {
		h -= missionBarH - 1
	}
	return m.spots(w, h)
}

func (m *Model) spots(w, h int) map[string]cardSpot {
	top := len(m.missionHeader(w))
	order, out := m.boardOrder(), map[string]cardSpot{}
	add := func(owners []int, x, off int) {
		for i, n := range owners {
			if n >= 0 && (i == 0 || owners[i-1] != n) {
				out[order[n].Handle] = cardSpot{x, top + i - off}
			}
		}
	}
	if m.phone() {
		owners, off := m.boardOwners(0, w, h-top-1)
		add(owners, 0, off)
		return out
	}
	cw := w / len(m.visibleLanes())
	for i := range m.visibleLanes() {
		owners, _ := m.boardOwners(i*cw, w, h)
		add(owners, i*cw, 0)
	}
	return out
}

func (m *Model) noteChanges(was, is []MissionCard) {
	if was == nil {
		return
	}
	watched := m.cardSpots()
	for i, c := range is {
		j := slices.IndexFunc(was, func(o MissionCard) bool { return o.Handle == c.Handle })
		if j < 0 {
			continue
		}
		text := changeText(was[j], c)
		if text != "" {
			if m.msn.news == nil {
				m.msn.news = map[string]missionNews{}
			}
			m.msn.news[c.Handle] = missionNews{text, now()}
		}
		if _, on := watched[c.Handle]; !on || m.motion.off || m.tick == nil {
			delete(m.motion.cards, c.Handle)
			continue
		}
		moved := was[j].Lane != c.Lane
		mv := m.motion.cards[c.Handle]
		if mv == nil && (moved || text != "") {
			mv = &cardMove{glow: spring{to: 1, k: &glowing}}
			m.motion.cards[c.Handle] = mv
		}
		if moved {
			mv.lane, is[i].Lane = c.Lane, was[j].Lane
		}
	}
}

func changeText(was, c MissionCard) string {
	if was.Lane != c.Lane && c.Lane == LaneDone {
		return "✓ " + c.Status
	}
	for _, s := range slices.Backward(c.Steps) {
		i := slices.IndexFunc(was.Steps, func(o MissionStep) bool { return o.ID == s.ID })
		if i >= 0 && was.Steps[i].Status != s.Status && s.Status == "passed" {
			return "✓ " + s.ID + " passed"
		}
	}
	for _, g := range c.Gates {
		i := slices.IndexFunc(was.Gates, func(o MissionGate) bool { return o.ID == g.ID })
		if i >= 0 && was.Gates[i].Status != g.Status {
			switch g.Status {
			case "accepted":
				return "✓ " + g.ID + " approved"
			case "changes_requested":
				return "↺ " + g.ID + " sent back"
			}
		}
	}
	return ""
}

func (m *Model) drawMoves(rows []string, w, h int) {
	if len(m.motion.cards) == 0 {
		return
	}
	spots, top := m.spots(w, h), len(m.missionHeader(w))
	cw := w
	if !m.phone() {
		cw = w/len(m.visibleLanes()) - 1
	}
	put := func(lines []string, x, y int) {
		for i, l := range lines {
			if r := y + i; r >= top && r < len(rows) {
				rows[r] = cut(rows[r], 0, x) + "\x1b[m" + l + "\x1b[m" + cut(rows[r], x+cw, w)
			}
		}
	}
	for _, c := range m.boardOrder() {
		mv, to := m.motion.cards[c.Handle], spots[c.Handle]
		switch {
		case mv == nil:
		case mv.glow.moving():
			saved := m.pal
			tone := m.pal.accent
			if int(mv.glow.pos*6)%2 == 0 {
				tone = m.pal.stateClaimed
			}
			m.pal.frame, m.pal.frameFocus = tone, tone
			put(m.missionCard(c, cw, true), to.x, to.y)
			m.pal = saved
		case mv.glide.moving():
			card := m.missionCard(c, cw, true)
			put(slices.Repeat([]string{strings.Repeat(" ", cw)}, len(card)), to.x, to.y)
			put(card, mv.from.x+eased(mv.glide.pos, to.x-mv.from.x), mv.from.y+eased(mv.glide.pos, to.y-mv.from.y))
		}
	}
}

func (m *Model) lanesBottom(w int) int {
	lanes, low := m.visibleLanes(), 0
	for _, l := range lanes {
		lines, _ := m.laneColumn(l, w/len(lanes))
		low = max(low, len(lines))
	}
	return low
}

func (m *Model) missionPeek(w, h int) []string {
	c, _, _ := m.selectedCard()
	if rows := m.timeline(c, w-4, h-2); rows != nil {
		return strings.Split(m.box(w, h, c.Title, strings.Join(rows, "\n"), false), "\n")
	}
	in, lw := w-4, stepCols(w-4)
	body := []string{fit(m.pal.fg(m.pal.text).Render(ansi.Truncate(c.Goal, in, "…")), in), ""}
	at := focusStep(c)
	steps, owners := m.stepList(c, lw-2, at)
	room := h - 4
	if over := len(steps) - room; over > 0 {
		from := max(0, min(over, slices.Index(owners, at)-1))
		steps = steps[from:]
	}
	side := m.inspector(c, in-lw, at)
	for i, l := range pad(steps, lw, room) {
		r := ""
		if i < len(side) {
			r = side[i]
		}
		body = append(body, fit(l, lw)+fit(r, in-lw))
	}
	return strings.Split(m.box(w, h, c.Title, strings.Join(body, "\n"), false), "\n")
}

type barButton struct {
	label string
	main  bool
	act   func() tea.Cmd
}

func (m *Model) missionBar() []barButton {
	if !m.phone() || m.mode != ModeNormal || m.msn.note != nil || !m.msn.loaded {
		return nil
	}
	more := barButton{"More", false, run(m.openMenu)}
	key := func(k string) func() tea.Cmd {
		return func() tea.Cmd { return m.modelKey(tea.KeyPressMsg{Code: rune(k[0]), Text: k}) }
	}
	c, opened := m.openMission()
	switch {
	case m.msn.pick != nil:
		return []barButton{{"Save", true, m.savePick}, {"▲", false, key("k")}, {"▼", false, key("j")}, {"‹", false, key("h")}, {"›", false, key("l")},
			{"✕", false, run(func() { m.msn.pick = nil })}}
	case m.msn.edits:
		return []barButton{{"Answer", true, m.answerMission}, {"Ask Cody", false, func() tea.Cmd { return m.askCody(c) }}, more}
	case !opened:
		done := fmt.Sprintf("Done %d", len(m.laneCards(LaneDone)))
		if m.msn.showDone {
			done = "Hide done"
		}
		return []barButton{{"New mission", false, m.newMission}, {done, false, run(m.toggleDone)}, more}
	}
	bar := []barButton{{"Chat", false, func() tea.Cmd { return m.openChat(c) }}, more}
	if g, waits := pendingGate(c); waits {
		return append(m.gateButtons(c, g), more)
	}
	if n := len(pendingEdits(c)); n > 0 {
		return append([]barButton{{fmt.Sprintf("Review %d", n), true, run(m.openEdits)}}, bar...)
	}
	if mv, ok := m.nextMove(c); ok && mission.Allow(actingProfile(m.actor), mv.needs) == nil {
		return append([]barButton{{strings.ToUpper(mv.hint[:1]) + mv.hint[1:], mv.needs != "retry", func() tea.Cmd { return m.makeMove(c, mv) }}}, bar...)
	}
	return bar
}

func (m *Model) gateButtons(c MissionCard, g MissionGate) []barButton {
	return []barButton{
		{"Approve", true, func() tea.Cmd { return m.approve(c.Handle, g.ID) }},
		{"Changes", false, func() tea.Cmd { return m.startDecide(c.Handle, g.ID, false) }},
	}
}

func barWidths(bar []barButton, w int) []int {
	parts := 0
	for _, b := range bar {
		parts++
		if b.main {
			parts++
		}
	}
	room := w - len(bar) - 1
	var out []int
	for i, b := range bar {
		n := room / parts
		if b.main {
			n *= 2
		}
		if i == len(bar)-1 {
			for _, o := range out {
				room -= o
			}
			n = room
		}
		out = append(out, n)
	}
	return out
}

func missionBarAt(bar []barButton, x, w int) int {
	left := 1
	for i, n := range barWidths(bar, w) {
		if x < left+n+1 {
			return i
		}
		left += n + 1
	}
	return len(bar) - 1
}

func (m *Model) missionBarRows(bar []barButton, w int) []string {
	widths := barWidths(bar, w)
	rows := make([]string, missionBarH)
	for r := range rows {
		line := " "
		for i, b := range bar {
			bg, fg := m.pal.solid, m.pal.bright
			if b.main {
				bg, fg = m.pal.stateBlocked, m.pal.pillText
			}
			text := ""
			if r == missionBarH/2 {
				text = ansi.Truncate(b.label, widths[i], "…")
			}
			left := (widths[i] - lg.Width(text)) / 2
			line += lg.NewStyle().Background(bg).Foreground(fg).Bold(true).Render(fit(strings.Repeat(" ", max(0, left))+text, widths[i])) + " "
		}
		rows[r] = fit(line, w)
	}
	return rows
}

func (m *Model) tapMissionBar(i int) tea.Cmd {
	m.focus = PaneMain
	bar := m.missionBar()
	if i < 0 || i >= len(bar) {
		return nil
	}
	return bar[i].act()
}

func (m *Model) tapMissionAnswer(row, button int) tea.Cmd {
	m.focus = PaneMain
	cards := m.boardOrder()
	if row < 0 || row >= len(cards) || m.msn.pick != nil || m.msn.note != nil {
		return nil
	}
	m.msn.sel = cards[row].Handle
	g, waits := pendingGate(cards[row])
	if !waits {
		return nil
	}
	return m.gateButtons(cards[row], g)[button].act()
}
