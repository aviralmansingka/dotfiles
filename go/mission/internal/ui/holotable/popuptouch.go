package holotable

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func keyPress(name string) tea.KeyPressMsg {
	named := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "any key": tea.KeyEscape, "tab": tea.KeyTab, "space": tea.KeySpace, "← →": tea.KeyRight}
	if code, ok := named[name]; ok {
		return tea.KeyPressMsg{Code: code}
	}
	if utf8.RuneCountInString(name) != 1 {
		return tea.KeyPressMsg{}
	}
	r, _ := utf8.DecodeRuneInString(name)
	return tea.KeyPressMsg{Code: r, Text: name}
}

func (m *Model) tapKey(name string) tea.Cmd { return m.key(keyPress(name)) }

func (m *Model) hintRows(w int, bold bool, sep string, pairs ...string) []string {
	var rows []string
	row, width := "", 0
	for i := 0; i+1 < len(pairs); i += 2 {
		part := m.pal.fg(m.pal.insert).Bold(bold).Render(pairs[i]) + m.pal.fg(m.pal.muted).Render(" "+pairs[i+1])
		if width > 0 && width+lg.Width(sep)+lg.Width(part) > w {
			rows, row, width = append(rows, row), "", 0
		}
		if width > 0 {
			row += m.pal.fg(m.pal.faint).Render(sep)
		}
		row += part
		width = lg.Width(row)
	}
	return append(rows, row)
}

func hintAt(row string, col int, pairs []string) (string, bool) {
	for i := 0; i+1 < len(pairs); i += 2 {
		hint := regexp.MustCompile(`(?:^|[^\pL\pN])(` + regexp.QuoteMeta(pairs[i]) + `[^\pL\pN]+` + regexp.QuoteMeta(pairs[i+1]) + `)`)
		at := hint.FindStringSubmatchIndex(row)
		if at != nil && col >= lg.Width(row[:at[2]])-1 && col <= lg.Width(row[:at[3]]) {
			return pairs[i], true
		}
	}
	return "", false
}

func labelAt(row string, col int, labels []string) int {
	from := 0
	for i, label := range labels {
		at := strings.Index(row[from:], label)
		if at < 0 {
			continue
		}
		x := lg.Width(row[:from+at])
		if col >= x-1 && col <= x+lg.Width(label) {
			return i
		}
		from += at + len(label)
	}
	return -1
}

type popup struct {
	box   []string
	x, y  int
	hints []string
}

func (m *Model) popupOpen() bool {
	return m.help || m.archiving != nil || m.projForm != nil || m.projImport != nil || m.runPick != nil || m.decisions != nil
}

func (m *Model) openPopup() (popup, bool) {
	var box string
	var hints []string
	bottom := false
	switch {
	case m.help:
		box = m.helpBox()
	case m.archiving != nil:
		box, hints = m.archiveBox(), []string{"y", "archive", "any key", "keep"}
	case m.projForm != nil:
		box, hints = m.projFormBox(), m.projFormHints()
	case m.projImport != nil:
		box, hints = m.projImportBox(), m.projImportHints()
	case m.runPick != nil:
		box, hints = m.runPickBox(), m.runPickHints()
	case m.decisions != nil:
		box, bottom = m.decisionBox()
		hints = m.decisionHints()
	default:
		return popup{}, false
	}
	p := popup{box: strings.Split(ansi.Strip(box), "\n"), hints: hints}
	p.x, p.y = max(0, (m.width-lg.Width(box))/2), max(0, (m.height-len(p.box))/2)
	if bottom {
		p.x, p.y = 0, max(0, m.height-len(p.box))
	}
	return p, true
}

func (m *Model) tapPopup(p popup, x, y int) tea.Cmd {
	col, row := x-p.x, y-p.y
	if row < 0 || row >= len(p.box) || col < 0 || col >= lg.Width(p.box[0]) {
		if f := m.projForm; f != nil && strings.TrimSpace(f.name.Value()+f.label.Value()) != "" {
			f.note = "enter creates it, esc drops it"
			return nil
		}
		return m.tapKey("esc")
	}
	if k, ok := hintAt(p.box[row], col, p.hints); ok {
		return m.tapKey(k)
	}
	switch {
	case m.help:
		m.help = false
	case m.projForm != nil:
		return m.tapProjForm(row - 1)
	case m.projImport != nil:
		return m.tapProjImport(row - 1)
	case m.runPick != nil:
		return m.tapRunPick(row - 1)
	case m.decisions != nil:
		return m.tapDecision(p.box, row, col)
	}
	return nil
}

func (m *Model) tapProjForm(row int) tea.Cmd {
	f := m.projForm
	last := formTakes
	if f.labelled {
		last = formLabel
	}
	if f.busy || row < 0 || row > last {
		return nil
	}
	focus := m.focusFormRow(row)
	if row == formRepo || row == formTakes {
		return m.tapKey("← →")
	}
	return focus
}

func (m *Model) tapProjImport(row int) tea.Cmd {
	p := m.projImport
	from, room := m.importWindow()
	if row < 0 || row >= min(room, len(p.list)-from) {
		return nil
	}
	p.cur = from + row
	return m.tapKey("space")
}

func (m *Model) tapRunPick(row int) tea.Cmd {
	p := m.runPick
	if p.confirm != nil {
		return m.tapKey("esc")
	}
	if i := row - runPickHead; p.input == nil && i >= 0 && i < len(p.rows) {
		p.cur = i
		if !p.rows[i].runnable() {
			return m.tapKey("i")
		}
		return m.tapKey("space")
	}
	return nil
}

var optionRow = regexp.MustCompile(`[(\[][ x•][)\]] (\d+)  `)

func (m *Model) tapDecision(box []string, row, col int) tea.Cmd {
	f := m.decisions
	d, ok := f.current()
	if !ok {
		return nil
	}
	tabs := 1
	if m.drawer() {
		tabs = 3
	}
	if row == tabs {
		if i := labelAt(box[row], col, m.decisionTabNames()); i >= 0 {
			f.tab = decisionTab(i)
		}
		return nil
	}
	if m.drawer() && row == 1 {
		items := m.decisionStrip()
		for i, x := 0, 2; i < len(items); i++ {
			if x += lg.Width(items[i]) + 1; col < x {
				if col >= m.width-4 {
					return m.moveDecision(1)
				}
				return m.moveDecision(i - f.cur)
			}
		}
		return nil
	}
	if !d.pending() {
		return nil
	}
	if ask := slices.IndexFunc(box, func(l string) bool { return strings.Contains(l, "❯") }); ask >= 0 && row >= ask {
		f.focusPrompt(true)
		return nil
	}
	f.focusPrompt(false)
	if f.tab != tabQuestion {
		return nil
	}
	for r := row; r > 0 && r >= row-1; r-- {
		if at := optionRow.FindStringSubmatch(box[r]); at != nil {
			n, _ := strconv.Atoi(at[1])
			if n <= len(d.opts) {
				f.note = ""
				f.toggle(d, n)
			}
			return nil
		}
	}
	return nil
}

func (m *Model) popupGesture(g gesture) (tea.Cmd, bool) {
	if m.actions != nil {
		if g.kind != gestDrag && g.kind != gestDragEnd {
			return nil, false
		}
		m.dragSteps(g, m.sheetRowH(), m.scrollSheet)
		return nil, true
	}
	p, open := m.openPopup()
	if !open && m.mode != ModeJump && m.mode != ModeFilter && m.mode != ModeLabel {
		return nil, false
	}
	switch g.kind {
	case gestTap, gestDoubleTap:
		if open {
			return m.tapPopup(p, g.x, g.y), true
		}
		return m.tapPrompt(g.x, g.y), true
	case gestDrag, gestDragEnd:
		m.dragSteps(g, 1, m.scrollPopup)
	case gestSwipe:
		if m.decisions != nil && !m.decisions.typing {
			return m.moveDecision(map[bool]int{true: -1, false: 1}[g.dx > 0]), true
		}
	}
	return nil, true
}

func (m *Model) dragSteps(g gesture, rowH int, scroll func(int)) {
	was := 0
	if m.dragBase != nil {
		was = *m.dragBase
	}
	at := g.dy / rowH
	scroll(was - at)
	m.dragBase = &at
	if g.kind == gestDragEnd {
		m.dragBase = nil
	}
}

func (m *Model) scrollSheet(delta int) {
	s := m.actions
	first, n := m.sheetWindow()
	if n < len(s.items) {
		s.sel = clampMove(max(0, min(first+delta, len(s.items)-n))+n/2, 0, len(s.items))
	}
}

func (m *Model) scrollPopup(delta int) {
	switch {
	case m.help:
		m.helpOff += delta
	case m.mode == ModeJump:
		m.jump.sel = clampMove(m.jump.sel, delta, max(1, len(m.jump.shown)))
	case m.projImport != nil:
		m.projImport.cur = clampMove(m.projImport.cur, delta, max(1, len(m.projImport.list)))
	case m.runPick != nil && m.runPick.input == nil:
		m.runPick.cur = clampMove(m.runPick.cur, delta, len(m.runPick.rows))
	case m.decisions != nil && !m.decisions.typing:
		if d, ok := m.decisions.current(); ok {
			m.decisions.opt = clampMove(m.decisions.opt, delta, max(1, len(d.opts)))
		}
	}
}

func listBoxRow(x, y, x0, bottom, w, h int, all []string, sel int) int {
	first, n, inner := listBoxLayout(all, w, h, sel)
	row := y - (bottom - 1 - n)
	if x < x0+2 || x >= x0+2+inner || row < 0 || row >= n {
		return -1
	}
	return first + row
}

func (m *Model) tapPrompt(x, y int) tea.Cmd {
	if m.mode == ModeJump && m.jump.missions {
		return m.tapMissionJump(x, y)
	}
	side, _, _ := m.columns()
	top, rows := m.headH(), m.mainRows()
	if m.view.kind == entryTasks && m.taskHeadShown() {
		top++
	}
	box := top + rows
	if m.onMissions() || m.promptOnSheet() || m.acting != nil && m.covered() {
		box = m.height - composerRows
	}
	if y >= box {
		if m.promptMark() != "" && x >= m.width-sendHitCols {
			return m.tapKey("enter")
		}
		if m.mode == ModeJump {
			m.jump.typing = true
		}
		return nil
	}
	if m.mode == ModeJump {
		if i := listBoxRow(x, y, side, box, m.mainLaid(), rows, m.jumpRows(), m.jump.sel); i >= 0 && i < len(m.jump.shown) {
			return m.pickJump(m.jump.shown[i])
		}
		return m.tapKey("esc")
	}
	if strings.TrimSpace(m.filter.Value()) != "" && !m.dropAsked {
		m.dropAsked, m.flash = true, "enter keeps this; tap again to drop it"
		return nil
	}
	return m.tapKey("esc")
}

func (m *Model) tapCompletion(x, y int) bool {
	c := m.comp
	if c == nil || len(c.cands) == 0 {
		return false
	}
	side, _, threadW := m.columns()
	x0, bottom, w, h := side, m.headH()+m.mainRows(), m.mainLaid(), m.mainRows()
	if m.replying {
		x0, w, h = side+m.mainDrawn()+m.threadEdge(), threadW-m.threadEdge(), m.listRows()
		bottom = m.headH() + 1 + h
		if m.sheet() {
			bottom = 1 + len(m.threadPin) + h
		}
	}
	i := listBoxRow(x, y, x0, bottom, w, h, m.completionRows(), c.sel)
	if i < 0 {
		return false
	}
	c.sel = i
	m.pick()
	return true
}

func (m *Model) viewerGesture(g gesture) tea.Cmd {
	vw := m.viewer
	switch g.kind {
	case gestTap, gestDoubleTap:
		if g.y == 0 && m.phone() {
			return m.closeViewer()
		}
		if g.y == m.height-1 {
			row := ansi.Strip(strings.Split(m.viewerFrame(), "\n")[g.y])
			if k, ok := hintAt(row, g.x, []string{"esc", "close", "o", "open"}); ok {
				return m.viewerKey(keyPress(k))
			}
		}
	case gestSwipe:
		if g.dx > 0 {
			return m.closeViewer()
		}
	case gestDrag, gestDragEnd:
		m.dragSteps(g, 1, func(d int) { vw.off = max(0, min(vw.off+d, max(0, len(vw.lines)-m.viewerRows()))) })
	}
	return nil
}
