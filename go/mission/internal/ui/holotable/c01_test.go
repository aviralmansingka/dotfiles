package holotable

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

// sideCells is the sidebar column of each frame row, full width, untrimmed.
func sideCells(m *Model) [][]rune {
	sideW, _, _ := m.columns()
	var out [][]rune
	for _, row := range plain(m)[1 : m.height-1] {
		out = append(out, []rune(row)[1:sideW-1]) // inside the border
	}
	return out
}

// The unread count is a pill at the right edge with at least one blank
// column before it; a long name is truncated with … before that gap.
func TestBadgeGapAndTruncation(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{100, 24}, {160, 45}} {
		s := tempStore(t)
		ctx := context.Background()
		names := []string{"m/dotfiles/holotable-comms-with-a-very-long-name", "m/dotfiles/bus-store", "ops"}
		for i, ch := range names {
			n := []int{12, 17, 3}[i]
			for j := range n {
				// Alternating authors keep each root a group of its own.
				author := []string{"aviral/captain", "aviral/trooper"}[j%2]
				if _, err := s.Post(ctx, bus.PostInput{Channel: ch, Author: author, Text: "x"}); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := s.Post(ctx, bus.PostInput{Channel: "aaa", Author: "aviral", Text: "mine"}); err != nil {
			t.Fatal(err)
		}
		m := open(t, s, "aviral", size[0], size[1])
		assertFrame(t, m, size[0], size[1])
		sideW, _, _ := m.columns()
		badges := 0
		for i, cells := range sideCells(m) {
			row := string(cells)
			loc := regexp.MustCompile(` (\d+)  $`).FindStringSubmatchIndex(row)
			if loc == nil || !strings.Contains(row, "#") {
				continue
			}
			badges++
			n := row[loc[2]:loc[3]]
			pill := len([]rune(row[:loc[0]])) // the pill's first column
			if pill != sideW-3-(len(n)+2) {   // inside the border, one column of margin
				t.Fatalf("%dx%d row %d %q: the badge is not at the right edge", size[0], size[1], i, row)
			}
			if cells[pill-1] != ' ' {
				t.Fatalf("%dx%d row %q: no gap before the badge", size[0], size[1], row)
			}
			if strings.Contains(row, "holotable-comms") || strings.Contains(row, "# holo") {
				if !strings.Contains(row, "…") {
					t.Fatalf("%dx%d: the long name is not truncated: %q", size[0], size[1], row)
				}
			}
			// The pill is drawn in the badge colour, with round ends.
			if !strings.Contains(m.Render(), m.roundPill(n)) {
				t.Fatalf("%dx%d: badge %q is not a filled pill", size[0], size[1], n)
			}
		}
		if badges < 3 {
			t.Fatalf("%dx%d: %d badges, want the three unread channels:\n%s", size[0], size[1], badges, strings.Join(sidebarRows(m), "\n"))
		}
		if row, _ := sideLine(m, "# aaa"); regexp.MustCompile(`\d`).MatchString(row) {
			t.Fatalf("a read channel shows a count: %q", row)
		}
	}
}

// inject replaces the open channel's rows with items, as an answer of the
// store would, with the read position at readPos.
func inject(m *Model, readPos int64, items ...item) {
	var posts []posted
	for _, it := range items {
		posts = append(posts, posted{id: it.msg.ID, author: it.msg.Author})
	}
	m.Update(itemsMsg{seq: m.seq + 1000, loc: m.Location(), items: items, readPos: readPos, posts: posts})
}

func root(id int64, author, text string, at time.Time) item {
	return item{msg: bus.Message{ID: id, Channel: "general", Author: author, Text: text, CreatedAt: at}}
}

// emptyGeneral opens a model on a store whose only channel is #general.
func emptyGeneral(t *testing.T, w, h int) *Model {
	s := tempStore(t)
	if err := s.CreateChannel(context.Background(), "general", false, "aviral"); err != nil {
		t.Fatal(err)
	}
	return open(t, s, "aviral", w, h)
}

// Consecutive roots by one author within five minutes form one group: one
// avatar and header, and the time in the gutter of a selected continuation.
func TestConsecutiveMessagesGroup(t *testing.T) {
	t.Parallel()
	m := emptyGeneral(t, 120, 40)
	t0 := time.Now().Add(-time.Hour)
	inject(m, 10,
		root(1, "aviral/captain", "first", t0),
		root(2, "aviral/captain", "second, two minutes on", t0.Add(2*time.Minute)),
		root(3, "aviral/captain", "third, ten minutes on", t0.Add(12*time.Minute)),
		root(4, "aviral/trooper", "fourth, someone else", t0.Add(13*time.Minute)),
		root(5, "aviral/captain", "fifth, back again", t0.Add(14*time.Minute)),
	)
	main := strings.Split(mainColumn(m), "\n")
	headers := 0
	for _, row := range main {
		if regexp.MustCompile(`(captain|trooper)  \d\d:\d\d`).MatchString(row) {
			headers++
		}
	}
	if headers != 4 {
		t.Fatalf("want 4 headers (1+2 grouped, 3, 4, 5), got %d:\n%s", headers, mainColumn(m))
	}
	for i, row := range main {
		if strings.Contains(row, "second, two minutes on") {
			if !strings.Contains(main[i-1], "first") {
				t.Fatalf("the grouped message does not sit right under the first:\n%s", mainColumn(m))
			}
			if regexp.MustCompile(`\d\d:\d\d`).MatchString(row) {
				t.Fatalf("an unselected continuation shows its time: %q", row)
			}
		}
	}
	press(m, "gg", "j")
	for _, row := range strings.Split(mainColumn(m), "\n") {
		if strings.Contains(row, "second, two minutes on") {
			if !strings.HasPrefix(strings.TrimLeft(row, " "), hhmm(t0.Add(2*time.Minute))) {
				t.Fatalf("the selected continuation lacks its time in the gutter: %q", row)
			}
		}
	}
	// The selection is a full-width tint, not a marker glyph.
	sel := bgSeq(m.pal.selBg)
	n := 0
	for _, row := range strings.Split(m.Render(), "\n") {
		if strings.Contains(row, sel) {
			n++
		}
	}
	if n != 1 || strings.Contains(mainColumn(m), "▌") || strings.Contains(mainColumn(m), "●") {
		t.Fatalf("want exactly one tinted row and no marker glyphs, got %d rows", n)
	}
}

// The thread line under a root: stacked participant badges, the reply
// count, unseen replies as N new, and the last reply time.
func TestThreadSummaryLine(t *testing.T) {
	t.Parallel()
	m := emptyGeneral(t, 120, 40)
	today := time.Now().Add(-time.Minute)
	yesterday := time.Now().AddDate(0, 0, -1)
	a := root(1, "aviral/captain", "a thread from yesterday", yesterday)
	a.replies, a.lastReply, a.participants = 3, yesterday, []string{"aviral/judge-x-1", "aviral/trooper-x-2"}
	a.others = []int64{2, 3, 4}
	b := root(5, "aviral/trooper", "a thread from today", today)
	b.replies, b.lastReply, b.participants = 1, today, []string{"aviral"}
	inject(m, 4, a, b) // the replies of a were seen up to 4: nothing new
	main := mainColumn(m)
	want := "J01   T02  3 replies  Last reply yesterday at " + hhmm(yesterday)
	if !strings.Contains(main, want) {
		t.Fatalf("summary lacks %q:\n%s", want, main)
	}
	if !strings.Contains(main, "AVI  1 reply  Last reply today at "+hhmm(today)) {
		t.Fatalf("today's summary is wrong:\n%s", main)
	}
	a.others = []int64{6, 7}
	inject(m, 5, a, b)
	if !strings.Contains(mainColumn(m), "J01   T02  3 replies  2 new  Last reply") {
		t.Fatalf("unseen replies are not counted as new:\n%s", mainColumn(m))
	}
	// "N replies" is in the link colour, "N new" in the New colour.
	if !strings.Contains(m.Render(), m.pal.fg(m.pal.link).Bold(true).Render("3 replies")) ||
		!strings.Contains(m.Render(), m.pal.fg(m.pal.newLine).Bold(true).Render("2 new")) {
		t.Fatal("summary colours are wrong")
	}
	// Narrow, the time goes first and the count stays.
	// Two pills (5 cells each, a cell apart) and a cell before the count.
	if got := pillCaps.Replace(ansi.Strip(m.summary(a, 2, 28))); got != " J01   T02  3 replies  2 new" {
		t.Fatalf("narrow summary %q", got)
	}
	// Narrower, the badge stack goes before the count is cut.
	if got := ansi.Strip(m.summary(a, 2, 18)); got != "3 replies  2 new" {
		t.Fatalf("narrowest summary %q", got)
	}
}

// The New divider sits right above the first root, by someone else, after
// the read position the channel opened with, and stays while it is open.
func TestNewDividerPlacement(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ctx := context.Background()
	var roots []bus.Message
	for i := range 4 {
		author := []string{"aviral/captain", "aviral/trooper"}[i%2]
		roots = append(roots, post(t, s, bus.PostInput{Channel: "general", Author: author, Text: fmt.Sprintf("root %d", i+1)}))
	}
	mine := post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "my own"})
	_ = mine
	if err := s.SetReadPosition(ctx, "aviral", "general", roots[1].ID); err != nil {
		t.Fatal(err)
	}
	m := open(t, s, "aviral", 120, 40)
	check := func() {
		t.Helper()
		rows := strings.Split(mainColumn(m), "\n")
		at := -1
		for i, row := range rows {
			if strings.Contains(row, "─ New ") {
				if at >= 0 {
					t.Fatalf("two New dividers:\n%s", mainColumn(m))
				}
				at = i
			}
		}
		if at < 0 || !strings.Contains(rows[at+1], "captain  ") || !strings.Contains(rows[at+2], "root 3") {
			t.Fatalf("the New divider is not right above root 3:\n%s", mainColumn(m))
		}
	}
	check()
	press(m, "gg", "jjj")
	check() // reading does not move it while the channel is open

	// A channel with nothing new has no divider; the actor's own posts never count.
	if err := s.SetReadPosition(ctx, "aviral", "general", roots[3].ID); err != nil {
		t.Fatal(err)
	}
	again := open(t, s, "aviral", 120, 40)
	if strings.Contains(mainColumn(again), " New ") {
		t.Fatalf("a read channel shows a New divider:\n%s", mainColumn(again))
	}
}

// Day dividers: a centred rule opens each day, named Today, Yesterday, or
// the date.
func TestDayDividers(t *testing.T) {
	t.Parallel()
	m := emptyGeneral(t, 120, 40)
	old := time.Now().AddDate(0, 0, -3)
	yesterday := time.Now().AddDate(0, 0, -1)
	inject(m, 10,
		root(1, "aviral/captain", "three days ago", old),
		root(2, "aviral/trooper", "yesterday one", yesterday),
		root(3, "aviral/captain", "yesterday two", yesterday.Add(time.Second)),
		root(4, "aviral/trooper", "today", time.Now()),
	)
	rows := strings.Split(mainColumn(m), "\n")
	var dividers []string
	rule := regexp.MustCompile(`^─+ (.+) ─+$`)
	for _, row := range rows {
		if r := rule.FindStringSubmatch(strings.TrimSpace(row)); r != nil {
			dividers = append(dividers, r[1])
			left := strings.Index(row, " "+r[1])
			right := len([]rune(row)) - len([]rune(row[:left])) - len([]rune(" "+r[1]+" "))
			if d := len([]rune(row[:left])) - right; d < -1 || d > 1 {
				t.Fatalf("divider %q is not centred: %q", r[1], row)
			}
		}
	}
	want := []string{dayLabel(old), "Yesterday", "Today"}
	if strings.Join(dividers, "|") != strings.Join(want, "|") {
		t.Fatalf("dividers %q, want %q:\n%s", dividers, want, mainColumn(m))
	}
	if !strings.Contains(dayLabel(old), old.Format("January 2")) {
		t.Fatalf("an older day is named %q", dayLabel(old))
	}
}

// The thread flyout: a Thread header naming the channel, the root in full,
// an "N replies" rule, the replies grouped, a quote block, and a reply
// composer at the bottom.
func TestThreadPaneLayout(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	r := post(t, s, bus.PostInput{Channel: "m/dotfiles/ops", Author: "aviral/captain", Text: "the root\nwith a second line"})
	q := post(t, s, bus.PostInput{Re: r.ID, Author: "aviral/trooper", Text: "first reply"})
	post(t, s, bus.PostInput{Re: r.ID, Author: "aviral/trooper", Text: "same author, grouped"})
	post(t, s, bus.PostInput{Re: r.ID, ReplyTo: q.ID, Author: "aviral/judge", Text: "quoting the first", Labels: map[string]string{"kind": "decision"}})
	m := open(t, s, "aviral", 160, 45)
	selectSide(t, m, "# ops") // with no #general, startup opens the inbox
	press(m, "enter", "enter")
	rows := strings.Split(threadColumn(m), "\n")
	trim := func(i int) string { return strings.Trim(rows[i], " │") }
	// The channel's header box spans the thread pane too; the divider
	// starts under its bottom edge without joining it, and the pane starts
	// with a plain title row. No subtitle repeats the channel.
	if !strings.HasPrefix(rows[4], "────") || !strings.HasSuffix(rows[4], "─╯") || !strings.HasPrefix(rows[5], "│") {
		t.Fatalf("the divider joins the header box or starts late: %q / %q", rows[4], rows[5])
	}
	if !strings.HasPrefix(trim(5), "Thread") || !strings.HasSuffix(trim(5), "esc close") || strings.Contains(threadColumn(m), "# ops · 3 replies") {
		t.Fatalf("thread title row %q", trim(5))
	}
	if !regexp.MustCompile(`^─+ Today ─+$`).MatchString(trim(6)) {
		t.Fatalf("no day divider above the root: %q", trim(6))
	}
	if !strings.HasPrefix(trim(7), "CAP  captain  ") || trim(8) != "the root" || trim(9) != "with a second line" {
		t.Fatalf("the root is not drawn in full:\n%s", threadColumn(m))
	}
	if !regexp.MustCompile(`^3 replies ─+$`).MatchString(trim(11)) {
		t.Fatalf("no replies rule under the root: %q", trim(11))
	}
	if !strings.HasPrefix(trim(12), "T01  trooper  ") || trim(13) != "first reply" || trim(14) != "same author, grouped" {
		t.Fatalf("the trooper's two replies are not one group:\n%s", threadColumn(m))
	}
	if !strings.HasPrefix(trim(16), "J01  judge  ") || trim(17) != "┃ trooper: first reply" || !strings.HasPrefix(trim(18), "quoting the first") || !strings.Contains(trim(18), "◆ decision") {
		t.Fatalf("the quote block or the labels are wrong:\n%s", threadColumn(m))
	}
	n := len(rows) // the composer is the last three rows
	if !strings.Contains(rows[n-3], "╭") || !strings.Contains(rows[n-2], "│ Reply…") || !strings.Contains(rows[n-1], "╰") {
		t.Fatalf("no reply composer at the bottom:\n%s", threadColumn(m))
	}
	// The channel stream shows the root once and none of the replies.
	main := mainColumn(m)
	if strings.Contains(main, "first reply") || strings.Contains(main, "quoting the first") {
		t.Fatalf("a reply is in the channel stream:\n%s", main)
	}
	if !strings.Contains(main, "T01   J01  3 replies") {
		t.Fatalf("the root lacks its thread line:\n%s", main)
	}
	// The main pane names the channel like Slack, with its path as the topic.
	if p := plain(m); !strings.Contains(p[1], "# ops") || !strings.Contains(p[3], "m/dotfiles/ops · 1 thread · 4 messages") {
		t.Fatalf("channel header %q / %q", p[0], p[1])
	}
	if !strings.Contains(plain(m)[m.height-2], "Message #ops") {
		t.Fatalf("composer placeholder: %q", plain(m)[m.height-2])
	}
}

// Wrapping never splits a word that fits, so a mention keeps its pill whole.
func TestWrapKeepsMentionsWhole(t *testing.T) {
	t.Parallel()
	lines := wrapWords("S02 kicking off: SQLite via modernc. @trooper-bus-store-1 you have it.\nsecond", 40)
	joined := strings.Join(lines, "|")
	if !strings.Contains(joined, "@trooper-bus-store-1") || lines[len(lines)-1] != "second" {
		t.Fatalf("wrap split a mention or lost a line: %q", lines)
	}
	for _, l := range lines {
		if lg.Width(l) > 40 {
			t.Fatalf("line wider than 40: %q", l)
		}
	}
	if got := wrapWords("abcdefghij", 4); strings.Join(got, "|") != "abcd|efgh|ij" {
		t.Fatalf("a long word is cut %q", got)
	}
}

// An unknown role's colour is a stable hash over the gruvbox accents, and
// the six roles each have a colour of their own.
func TestDistinctStableActorColours(t *testing.T) {
	t.Parallel()
	p := newPalette(true)
	set := map[string]bool{}
	for _, c := range p.authors {
		set[fmt.Sprint(c)] = true
	}
	for _, a := range append(DemoActors, "aviral/pi-editor", "ana/editor", "x/y") {
		c := fmt.Sprint(p.author(a))
		if !set[c] || fmt.Sprint(newPalette(true).author(a)) != c {
			t.Fatalf("%s's colour %s is not a stable accent", a, c)
		}
	}
	roles := map[string]bool{}
	for _, c := range []any{p.roleHuman, p.roleCommander, p.roleCaptain, p.roleTrooper, p.roleJudge, p.roleScout} {
		roles[fmt.Sprint(c)] = true
	}
	if len(roles) != 6 {
		t.Fatalf("the six roles share colours: %d distinct", len(roles))
	}
}
