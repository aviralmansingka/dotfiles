package holotable

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"mission.local/prototype/internal/ports/bus"
)

// cellBgs reads a rendered frame as a terminal would and returns each
// cell's background as #rrggbb, or "" for the terminal's own.
func cellBgs(frame string) [][]string {
	var out [][]string
	for _, row := range strings.Split(frame, "\n") {
		var cells []string
		bg := ""
		for i := 0; i < len(row); {
			if row[i] == 0x1b && i+1 < len(row) && row[i+1] == '[' {
				j := i + 2
				for j < len(row) && (row[j] < 0x40 || row[j] > 0x7e) {
					j++
				}
				if j < len(row) && row[j] == 'm' {
					bg = applySGR(bg, row[i+2:j])
				}
				i = j + 1
				continue
			}
			_, size := utf8.DecodeRuneInString(row[i:])
			cells = append(cells, bg)
			i += size
		}
		out = append(out, cells)
	}
	return out
}

// applySGR applies one SGR sequence's parameters to the background.
func applySGR(bg, params string) string {
	if params == "" {
		return ""
	}
	ps := strings.Split(params, ";")
	for k := 0; k < len(ps); k++ {
		switch ps[k] {
		case "0", "":
			bg = ""
		case "49":
			bg = ""
		case "38", "48":
			if k+1 < len(ps) && ps[k+1] == "2" && k+4 < len(ps) {
				if ps[k] == "48" {
					r, _ := strconv.Atoi(ps[k+2])
					g, _ := strconv.Atoi(ps[k+3])
					b, _ := strconv.Atoi(ps[k+4])
					bg = fmt.Sprintf("#%02x%02x%02x", r, g, b)
				}
				k += 4
			} else if k+1 < len(ps) && ps[k+1] == "5" {
				if ps[k] == "48" {
					bg = "256:" + ps[k+2]
				}
				k += 2
			}
		}
	}
	return bg
}

// solidBgs are the fills a frame may carry: the selection bars, the chips'
// and composer's fill, and the pills and badges. Every other cell is the
// terminal's background.
func solidBgs(m *Model) map[string]string {
	p := m.pal
	set := map[string]string{
		hexOf(p.selBg): "focused selection", hexOf(p.selDim): "unfocused selection", hexOf(p.solid): "chip or composer",
		hexOf(p.badge): "unread pill", hexOf(p.selfBg): "self mention", hexOf(p.mentionBg): "mention", hexOf(p.bright): "action button",
	}
	for _, c := range append([]color.Color{p.roleHuman, p.roleCommander, p.roleCaptain, p.roleTrooper, p.roleJudge, p.roleScout}, p.authors...) {
		set[hexOf(c)] = "badge"
	}
	return set
}

// assertTransparent checks that a frame paints no background but the solid
// elements', and none at all on borders, header boxes and blank list cells
// outside the selection.
func assertTransparent(t *testing.T, m *Model, what string) {
	t.Helper()
	frame := m.Render()
	if strings.Contains(frame, "48;5;") {
		t.Fatalf("%s: a 256-colour background", what)
	}
	allowed := solidBgs(m)
	runes := [][]rune{}
	for _, r := range plain(m) {
		runes = append(runes, []rune(r))
	}
	sideW, mainW, _ := m.columns()
	for y, row := range cellBgs(frame) {
		for x, bg := range row {
			if bg == "" {
				continue
			}
			if _, ok := allowed[bg]; !ok {
				t.Fatalf("%s: cell %d,%d %q has background %s:\n%s", what, x, y, string(runes[y][x]), bg, strings.Join(plain(m), "\n"))
			}
			if strings.ContainsRune("╭╮╰╯│─├┤", runes[y][x]) && !(bg == hexOf(m.pal.selBg) || bg == hexOf(m.pal.selDim)) {
				t.Fatalf("%s: border cell %d,%d %q has background %s", what, x, y, string(runes[y][x]), bg)
			}
			// The main pane's header box is all transparent.
			if y < m.headH() && x >= sideW && x < sideW+mainW && mainW > 0 && bg != hexOf(m.pal.solid) {
				t.Fatalf("%s: header cell %d,%d %q has background %s", what, x, y, string(runes[y][x]), bg)
			}
		}
	}
}

// C01 visual 1 and 3: no pane paints a background. The sidebar, the main
// pane, the thread pane and the task card are the terminal's own; only the
// selection bar, chips, the composer's fill, pills and badges are solid.
func TestNoPaneBackgrounds(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {160, 45}} {
		m := seeded(t, size[0], size[1])
		assertTransparent(t, m, fmt.Sprintf("%v channel", size))
		press(m, "enter")
		assertTransparent(t, m, fmt.Sprintf("%v thread", size))
		press(m, "ctrl+h")
		assertTransparent(t, m, fmt.Sprintf("%v sidebar focused", size))
		press(m, "gi")
		assertTransparent(t, m, fmt.Sprintf("%v inbox", size))
		press(m, "i", "hello")
		assertTransparent(t, m, fmt.Sprintf("%v composer", size))
		press(m, "esc", "?")
		assertTransparent(t, m, fmt.Sprintf("%v help", size))
		tm, _, _ := tasksAt(t, size[0], size[1])
		assertTransparent(t, tm, fmt.Sprintf("%v tasks", size))
		press(tm, "/", "label:area=cli", "enter", "enter")
		assertTransparent(t, tm, fmt.Sprintf("%v card with chips", size))
	}
	// The selection bar spans the pane, and the composer's fill its inside.
	m := seeded(t, 120, 40)
	sideW, mainW, _ := m.columns()
	bgs := cellBgs(m.Render())
	selRows := 0
	for y, row := range bgs {
		if row[sideW+2] == hexOf(m.pal.selBg) && row[sideW+mainW-1] == hexOf(m.pal.selBg) {
			selRows++
		}
		if y == m.height-2 && (row[sideW+2] != hexOf(m.pal.solid) || row[sideW+1] != "" || row[sideW] != "") {
			t.Fatalf("the composer's inside is not filled, or its border is: %v", row[sideW:sideW+5])
		}
	}
	if selRows == 0 {
		t.Fatal("no full-width selection bar in the main pane")
	}
	for y := m.headH(); y < m.height-1; y++ {
		if bgs[y][1] != "" && bgs[y][1] != hexOf(m.pal.selDim) {
			t.Fatalf("sidebar row %d has background %s", y, bgs[y][1])
		}
	}
}

// C01 visual 3: text on a selection bar is brightened, muted to grey2 and
// faint to grey1, so the focused sidebar row's count and a selected row's
// faint id keep their contrast.
func TestSelectionLiftsTheGreys(t *testing.T) {
	m := seeded(t, 120, 40)
	line := m.pal.fg(m.pal.muted).Render("count") + " " + m.pal.fg(m.pal.faint).Bold(true).Render("id")
	got := m.selected(line, 20, true)
	if strings.Contains(got, fgParams(m.pal.faint)) || !strings.Contains(got, fgParams(m.pal.grey2)+"m"+"count") ||
		!strings.Contains(got, fgParams(m.pal.muted)+"m"+"id") || !strings.Contains(got, bgSeq(m.pal.selBg)) {
		t.Fatalf("lifted %q", got)
	}
	if r := contrast(m.pal.grey2, m.pal.selBg); r < 2.7 {
		t.Fatalf("a lifted count on the focused row: %.2f", r)
	}
	if r := contrast(m.pal.muted, m.pal.selDim); r < 2.7 {
		t.Fatalf("lifted faint on the unfocused row: %.2f", r)
	}
	// The focused sidebar row's open-task count is drawn grey2.
	press(m, "ctrl+h", "gg", "jj")
	if m.side[m.sideCur].kind != entryTasks {
		t.Skip("setup: the cursor is not on Tasks")
	}
	sideW, _, _ := m.columns()
	for _, row := range strings.Split(m.Render(), "\n") {
		if strings.Contains(row, "Tasks") && strings.Contains(row, bgSeq(m.pal.selBg)) && strings.Contains(row, fgParams(m.pal.muted)+"m") {
			t.Fatalf("the focused Tasks row keeps a grey1 count (%d): %q", sideW, row)
		}
	}
}

// C01 visual 2: every pane's header is a rounded box: its title row, a
// thin divider, then the meta line or the tabs and chips. The bottom edges
// line up across the frame, and the focused pane's box is the bright one.
func TestHeaderBoxes(t *testing.T) {
	m := seeded(t, 160, 45)
	press(m, "enter")
	sideW, mainW, threadW := m.columns()
	rows := plain(m)
	cut := func(y, from, w int) string { return string([]rune(rows[y])[from : from+w]) }
	main, thread := sideW, sideW+mainW+1
	for _, c := range []struct {
		x, w  int
		title string
		sub   string
	}{
		{main, mainW, "# general", "5 threads · 9 messages"},
		{thread, threadW - 1, "Thread", "# general · "},
	} {
		if !strings.HasPrefix(cut(0, c.x, c.w), "╭─") || !strings.HasSuffix(cut(0, c.x, c.w), "─╮") ||
			!strings.HasPrefix(cut(1, c.x, c.w), "│ "+c.title) ||
			!strings.HasPrefix(cut(2, c.x, c.w), "├─") || !strings.HasSuffix(cut(2, c.x, c.w), "─┤") ||
			!strings.HasPrefix(cut(3, c.x, c.w), "│ "+c.sub) ||
			!strings.HasPrefix(cut(4, c.x, c.w), "╰─") || !strings.HasSuffix(cut(4, c.x, c.w), "─╯") {
			t.Fatalf("%s's header is not a box with a divider:\n%s", c.title, strings.Join(rows[:6], "\n"))
		}
	}
	// The thread has focus: its box is aqua, the main pane's bg5.
	frame := m.Render()
	if m.focus != PaneThread || !strings.Contains(frame, m.pal.fg(m.pal.frameFocus).Render("├"+strings.Repeat("─", threadW-3)+"┤")) ||
		!strings.Contains(frame, m.pal.fg(m.pal.frame).Render("├"+strings.Repeat("─", mainW-2)+"┤")) {
		t.Fatal("the focused box is not the bright one")
	}
	if strings.Contains(frame, m.pal.fg(m.pal.title).Bold(true).Render("Thread")) == false {
		t.Fatal("the thread title is not bright and bold")
	}
	// Tasks: the title row, the divider, the tabs; chips under them.
	tm, _, _ := tasksAt(t, 160, 45)
	rows = plain(tm)
	if !strings.Contains(rows[1], "│ tasks  oldest first") || !strings.Contains(rows[2], "├─") || !strings.Contains(rows[3], "│ open waiting ready") {
		t.Fatalf("the tasks header:\n%s", strings.Join(rows[:6], "\n"))
	}
	press(tm, "enter")
	_, mainW, threadW = tm.columns()
	rows = plain(tm)
	card := sideW + mainW + 1
	if !strings.HasPrefix(cut(1, card, threadW-1), "│ task ") || !strings.HasPrefix(cut(3, card, threadW-1), "│ in #") {
		t.Fatalf("the card's header:\n%s", strings.Join(rows[:6], "\n"))
	}
}

// C01 visual 4: red is for alerts; the commander is orange, and a repo's
// commander names its repo outside that repo's channels.
func TestCommanderIsOrangeAndNamesItsRepo(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/commander-dotfiles", Text: "from the top"})
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/commander", Text: "bare"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/commander-dotfiles", Text: "in the repo"})
	m := open(t, s, "aviral", 160, 45)
	if b := m.badge("aviral/commander-dotfiles"); !strings.Contains(b, bgCode(bgSeq(m.pal.roleCommander))) || hexOf(m.pal.roleCommander) != gbOrng {
		t.Fatalf("the commander's badge is not orange: %q", b)
	}
	if b, role, repo, _ := RoleBadge("aviral/commander-dotfiles"); b != "COM" || role != RoleCommander || repo != "dotfiles" {
		t.Fatalf("parse: %q %s %q", b, role, repo)
	}
	main := mainColumn(m)
	if !strings.Contains(main, "COM  commander-dotfiles · dotfiles  ") || !strings.Contains(main, "COM  commander  ") || strings.Contains(main, "commander · ") {
		t.Fatalf("#general: want the repo suffix on commander-dotfiles only:\n%s", main)
	}
	selectSide(t, m, "# bus-store")
	press(m, "enter")
	if main := mainColumn(m); !strings.Contains(main, "COM  commander-dotfiles  ") || strings.Contains(main, "· dotfiles") {
		t.Fatalf("the repo's own channel names the repo:\n%s", main)
	}
	// The demo's commander is the dotfiles repo's.
	if DemoActors[1] != "aviral/commander-dotfiles" {
		t.Fatalf("the demo commander is %s", DemoActors[1])
	}
	// No red in the frame but the alerts: the pills and the New rule.
	sm := seeded(t, 160, 45)
	red := fgParams(sm.pal.alert)
	for _, row := range strings.Split(sm.Render(), "\n") {
		plainRow := strings.Join(strings.Fields(strings.TrimSpace(stripANSI(row))), " ")
		if strings.Contains(row, red) && !strings.Contains(plainRow, "New") && !strings.Contains(plainRow, " new") {
			t.Fatalf("red outside an alert: %q", plainRow)
		}
	}
}

// C01 visual 5: transient messages show in one place, the bottom edge of
// the main pane's header box, and clear on the next key.
func TestNoticeInTheHeaderBox(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	m := open(t, s, "aviral", 120, 30)
	press(m, "]")
	sideW, mainW, _ := m.columns()
	edge := string([]rune(plain(m)[m.headH()-1])[sideW : sideW+mainW])
	if !strings.HasPrefix(edge, "╰─") || !strings.HasSuffix(edge, " no other channel has unread messages ─╯") {
		t.Fatalf("the notice is not in the header box's bottom edge: %q", edge)
	}
	for _, row := range plain(m)[m.headH():] {
		if strings.Contains(row, "no other channel") {
			t.Fatal("the notice shows twice")
		}
	}
	press(m, "j")
	if strings.Contains(strings.Join(plain(m), "\n"), "no other channel") {
		t.Fatal("the notice outlived the next key")
	}
	// Keys and help say nothing of modes.
	for _, b := range Keymap {
		for _, word := range []string{"insert mode", "normal mode", "NORMAL", "INSERT"} {
			if strings.Contains(b.Help().Desc, word) {
				t.Fatalf("%s: %q", b.Help().Key, b.Help().Desc)
			}
		}
	}
}

// C01 visual 7: the tasks view and the task card have no composer.
func TestTasksHaveNoComposer(t *testing.T) {
	m, _, _ := tasksAt(t, 160, 45)
	frame := strings.Join(plain(m), "\n")
	if strings.Contains(frame, "start a task") || strings.Contains(frame, "Open a channel to write") {
		t.Fatalf("the tasks view has a composer:\n%s", frame)
	}
	if m.mainRows() != m.height-m.headH() {
		t.Fatalf("the list does not take the composer's rows: %d of %d", m.mainRows(), m.height)
	}
	press(m, "enter")
	frame = strings.Join(plain(m), "\n")
	if strings.Contains(frame, "reply to thread") || strings.Contains(frame, "Reply…") {
		t.Fatalf("the card has a composer:\n%s", frame)
	}
	press(m, "i")
	if m.mode != ModeNormal || m.composer.Focused() || !strings.Contains(strings.Join(plain(m), "\n"), "tasks have no composer") {
		t.Fatal("i in the tasks view did not say there is no composer")
	}
	// The / filter still opens a box at the bottom while it is typed.
	press(m, "q", "/")
	if rows := plain(m); !strings.Contains(rows[len(rows)-2], "channel: label:") {
		t.Fatalf("the filter box is not at the bottom: %q", rows[len(rows)-2])
	}
	press(m, "esc")
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
