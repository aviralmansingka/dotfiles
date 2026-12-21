package holotable

import (
	"context"
	"fmt"
	"image/color"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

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
			if bg == "" || runes[y][x] == '▀' {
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
	for _, size := range [][2]int{{100, 24}, {160, 45}} {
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
	// A fresh state file: the models above saved the inbox as the last view.
	t.Setenv(StateEnv, filepath.Join(t.TempDir(), "holotable.json"))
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
	t.Parallel()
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

// C01 visual 2, as round 2 revised it: one header box spans the main pane
// and the thread pane or card, as Slack's channel header does: its title
// row, a thin divider, then the meta line or the tabs and chips. The
// divider between the panes starts on the row under it without joining its
// border, so its focus colour never changes the box's, and runs to the
// last row; the side pane starts with a plain title row.
func TestSharedHeaderAndDivider(t *testing.T) {
	m := seeded(t, 160, 45)
	press(m, "enter")
	sideW, mainW, threadW := m.columns()
	rows := assertFrame(t, m, 160, 45)
	cut := func(y, from, w int) string { return string([]rune(rows[y])[from : from+w]) }
	full := mainW + threadW
	if !strings.HasPrefix(cut(0, sideW, full), "╭─") || !strings.HasSuffix(cut(0, sideW, full), "─╮") ||
		!strings.HasPrefix(cut(1, sideW, full), "│ # general") || !strings.HasSuffix(cut(1, sideW, full), "│") ||
		!strings.HasPrefix(cut(2, sideW, full), "├─") || !strings.HasSuffix(cut(2, sideW, full), "─┤") ||
		!strings.HasPrefix(cut(3, sideW, full), "│ 5 threads · 9 messages") ||
		!strings.HasPrefix(cut(4, sideW, full), "╰─") || !strings.HasSuffix(cut(4, sideW, full), "─╯") {
		t.Fatalf("the header box does not span the main and thread panes:\n%s", strings.Join(rows[:6], "\n"))
	}
	at := sideW + mainW
	if c := []rune(rows[m.headH()-1])[at]; c != '─' {
		t.Fatalf("the header's bottom edge is broken above the divider: %q", rows[m.headH()-1])
	}
	for y := m.headH(); y < m.height; y++ {
		if c := ansi.Cut(rows[y], at, at+1); c != "│" { // by cell: a 📎 is two
			t.Fatalf("row %d: the divider has a gap at column %d: %q", y, at, rows[y])
		}
	}
	// The composers stay inside their panes, clear of the divider.
	for y := m.height - composerRows; y < m.height; y++ {
		r := []rune(rows[y])
		if r[at-1] != ' ' || r[at+1] != ' ' || !strings.ContainsAny(string(r[sideW:at]), "╭│╰") || !strings.ContainsAny(string(r[at+1:]), "╭│╰") {
			t.Fatalf("row %d: a composer runs into the divider: %q", y, rows[y])
		}
	}
	title := strings.TrimSpace(cut(m.headH(), at+1, threadW-1))
	if !strings.HasPrefix(title, "Thread") || !strings.HasSuffix(title, "q close") || strings.Contains(strings.Join(rows, "\n"), "# general · ") {
		t.Fatalf("the thread pane's title row %q, or its subtitle is still drawn", title)
	}
	if !strings.Contains(m.Render(), m.pal.fg(m.pal.title).Bold(true).Render("Thread")) {
		t.Fatal("the thread title is not bright and bold")
	}

	// Focus: the thread pane has it, so the divider is aqua and
	// the header box is bg5; with the main pane focused, the reverse.
	divider := func(c color.Color) bool {
		for _, row := range strings.Split(m.Render(), "\n")[m.headH():] {
			if !strings.Contains(row, m.pal.fg(c).Render("│")) {
				return false
			}
		}
		return !strings.Contains(m.Render(), "┬")
	}
	box := func(c color.Color) bool {
		return strings.Contains(m.Render(), m.pal.fg(c).Render("├"+strings.Repeat("─", full-2)+"┤"))
	}
	if m.focus != PaneThread || !divider(m.pal.frameFocus) || !box(m.pal.frame) {
		t.Fatal("with the thread focused: the divider is not aqua, or the header is")
	}
	press(m, "shift+tab")
	if m.focus != PaneMain || !divider(m.pal.frame) || !box(m.pal.frameFocus) {
		t.Fatal("with the main pane focused: the header is not aqua, or the divider is")
	}

	// Tasks: the title row, the divider, the tabs split by muted │; the card
	// beside the list has a title row of its own and no "in #channel".
	tm, _, _ := tasksAt(t, 160, 45)
	rows = plain(tm)
	if !strings.Contains(rows[1], "│ tasks  oldest first") || !strings.Contains(rows[2], "├─") ||
		!strings.Contains(rows[3], "│ open │ waiting │ ready │ claimed │ blocked │ completed │ failed │ canceled │ all ") {
		t.Fatalf("the tasks header:\n%s", strings.Join(rows[:6], "\n"))
	}
	if !strings.Contains(tm.Render(), tm.pal.fg(tm.pal.frame).Render(" │ ")) {
		t.Fatal("the tab dividers are not the border colour")
	}
	press(tm, "enter")
	_, mainW, threadW = tm.columns()
	rows = plain(tm)
	if c := []rune(rows[tm.headH()-1])[sideW+mainW]; c != '─' || !strings.HasPrefix(cut(tm.headH(), sideW+mainW+1, threadW-1), " task ") {
		t.Fatalf("the card beside the list:\n%s", strings.Join(rows[:8], "\n"))
	}
	if strings.Contains(strings.Join(rows, "\n"), "in #") && !strings.Contains(strings.Join(rows, "\n"), "open thread in #") {
		t.Fatal("the card still says in #channel")
	}
	// At 100 columns the card covers the list: the header box carries its
	// title and q close, over the tabs, and no divider is drawn.
	nm, _, _ := tasksAt(t, 100, 24)
	press(nm, "enter")
	rows = assertFrame(t, nm, 100, 24)
	sideW, _, _ = nm.columns()
	if !strings.HasPrefix(cut(1, sideW, 100-sideW), "│ task") || !strings.HasSuffix(cut(1, sideW, 100-sideW), "q close │") ||
		!strings.Contains(rows[3], "open │ waiting") || strings.ContainsRune(rows[nm.headH()-1], '┬') {
		t.Fatalf("the covering card's header:\n%s", strings.Join(rows[:6], "\n"))
	}
	if !strings.Contains(nm.Render(), nm.pal.fg(nm.pal.frameFocus).Render("╭"+strings.Repeat("─", 100-sideW-2)+"╮")) {
		t.Fatal("the covering card has focus, but its header box is not aqua")
	}
}

// Round 2: i with the thread pane focused writes in the thread's Reply
// composer, not the channel's; esc leaves it, as in the channel composer.
// The draft stays with its thread. (S03: enter sends it.)
func TestIInTheThreadWritesTheReply(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45)
	press(m, "enter")
	if m.focus != PaneThread {
		t.Fatal("setup: the thread pane has no focus")
	}
	press(m, "i", "on it")
	if m.mode != ModeInsert || !m.replying || !m.reply.Focused() || m.composer.Focused() || m.reply.Value() != "on it" || m.composer.Value() != "" {
		t.Fatalf("i in the thread: mode %s replying %v reply %q composer %q", m.mode, m.replying, m.reply.Value(), m.composer.Value())
	}
	rows := plain(m)
	sideW, mainW, _ := m.columns()
	if r := []rune(rows[m.height-2]); !strings.Contains(string(r[sideW+mainW:]), "│ on it") || strings.Contains(string(r[:sideW+mainW]), "on it") {
		t.Fatalf("the reply is not drawn in the thread's composer: %q", rows[m.height-2])
	}
	if !strings.Contains(m.Render(), fgParams(m.pal.frameFocus)+"m╭") {
		t.Fatal("the Reply composer is not drawn focused")
	}
	threadID := m.threadID
	press(m, "enter")
	if m.mode != ModeNormal || m.replying || m.reply.Value() != "" || m.focus != PaneThread {
		t.Fatalf("enter did not send and leave the Reply composer: mode %s reply %q", m.mode, m.reply.Value())
	}
	press(m, "i", "jk")
	if m.mode != ModeInsert || m.reply.Value() != "jk" || m.threadID != threadID {
		t.Fatalf("j/k left the composer or moved the thread: %q", m.reply.Value())
	}
	if got, _ := m.store.Read(context.Background(), bus.ReadFilter{Thread: threadID}); got[len(got)-1].Text != "on it" || got[len(got)-1].Re != threadID {
		t.Fatalf("enter in the Reply composer did not reply in the thread: %+v", got[len(got)-1])
	}
	press(m, "esc")
	if m.mode != ModeNormal || m.replying || m.reply.Focused() || m.focus != PaneThread || m.reply.Value() != "jk" {
		t.Fatal("esc did not leave the reply as the channel composer's esc does")
	}
	// From the main pane, i is the channel's composer again.
	press(m, "shift+tab", "i", "x")
	if m.replying || m.composer.Value() != "x" || m.reply.Value() != "jk" {
		t.Fatal("i in the main pane did not write in the channel composer")
	}
	press(m, "esc")
	// Another thread starts with an empty Reply composer.
	press(m, "k")
	if m.threadID == threadID || m.reply.Value() != "" {
		t.Fatal("the draft followed the selection into another thread")
	}
}

// C01 visual 4: red is for alerts; the commander is orange, and a repo's
// commander names its repo outside that repo's channels.
func TestCommanderIsOrangeAndNamesItsRepo(t *testing.T) {
	t.Parallel()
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
	// No red in the frame but the alerts: the pills (with their round caps)
	// and the New rule.
	sm := seeded(t, 160, 45, WithGraphics(env("TERM_PROGRAM", "rex"), nil))
	red := fgParams(sm.pal.alert)
	for _, row := range strings.Split(sm.Render(), "\n") {
		plainRow := strings.Join(strings.Fields(strings.TrimSpace(stripANSI(row))), " ")
		if strings.Contains(row, red) && !strings.Contains(plainRow, "New") && !strings.Contains(plainRow, " new") &&
			!strings.Contains(plainRow, pillCapLeft) {
			t.Fatalf("red outside an alert: %q", plainRow)
		}
	}
}

// C01 visual 5: transient messages show in one place, the bottom edge of
// the main pane's header box, and clear on the next key.
func TestNoticeInTheHeaderBox(t *testing.T) {
	t.Parallel()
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
	// All rows under the header box but the column headers' go to the list.
	if m.mainRows() != m.height-m.headH()-taskHeadRows {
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

// The tasks list has a fixed row of column headers, lined up with the
// rows' columns, that stays put while the list scrolls.
func TestTaskColumnHeaders(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {100, 30}, {100, 24}} {
		m, _, _ := tasksAt(t, size[0], size[1])
		rows := assertFrame(t, m, size[0], size[1])
		head := rows[m.headH()]
		want := []string{"state", "task", "age"}
		if m.taskCols.wide {
			want = []string{"state", "task", "status", "channel", "age"}
		}
		last := -1
		for _, w := range want {
			i := strings.Index(head, " "+w)
			if i <= last {
				t.Fatalf("%dx%d: column header %q missing or out of order: %q", size[0], size[1], w, head)
			}
			last = i
		}
		// "state" sits over the state's word, past its icon, and "task" over
		// the step id.
		col := func(s, sub string) int { return len([]rune(s[:strings.Index(s, sub)])) }
		first := rows[m.headH()+taskHeadRows]
		word := strings.TrimLeft(string([]rune(first)[col(head, "state")-2:]), " ")
		if !strings.HasPrefix(string([]rune(first)[col(head, "state"):]), strings.Fields(word)[1]) ||
			col(head, "task") != col(first, "S0") {
			t.Fatalf("%dx%d: headers do not line up with the first row:\n%s\n%s", size[0], size[1], head, first)
		}
		press(m, "G")
		if got := assertFrame(t, m, size[0], size[1])[m.headH()]; got != head {
			t.Fatalf("%dx%d: the column headers scrolled away: %q", size[0], size[1], got)
		}
	}
}

// Every task is exactly two rows, with no blank row between tasks: the
// columns, then its tags under the task column.
func TestTaskRowsAreTwoLines(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {100, 24}} {
		m, _, _ := tasksAt(t, size[0], size[1])
		lines, _, start, end := m.taskLines(m.mainVP.Width())
		if len(lines) != 2*len(m.taskRows) || end-start != 2 {
			t.Fatalf("%dx%d: %d lines for %d tasks, selection %d..%d", size[0], size[1], len(lines), len(m.taskRows), start, end)
		}
		for i, task := range m.taskRows {
			first, second := ansi.Strip(lines[2*i]), ansi.Strip(lines[2*i+1])
			if strings.TrimSpace(first) == "" {
				t.Fatalf("%dx%d: task %d has a blank first row", size[0], size[1], i)
			}
			for k, v := range task.Labels {
				if strings.HasPrefix(k, "board.") {
					continue
				}
				if tag := k + "=" + v; strings.Contains(first, tag) {
					t.Fatalf("%dx%d: tag %s is on the first row: %q", size[0], size[1], tag, first)
				}
			}
			if task.Labels["area"] != "" && !strings.Contains(second, "area=") {
				t.Fatalf("%dx%d: tags missing from the second row: %q", size[0], size[1], second)
			}
		}
	}
}
