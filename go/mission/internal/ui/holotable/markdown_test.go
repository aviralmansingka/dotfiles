package holotable

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

const everyElement = "# Release plan\n\n" +
	"Ship **bold** moves, *careful* ones, and `go test ./...` first. Ask @trooper-holotable-1 when stuck.\n\n" +
	"- wrap bullets with a hanging indent so the second line lines up under the text\n" +
	"- second\n\n" +
	"1. first step\n" +
	"2. second step, long enough to wrap at forty columns for sure\n\n" +
	"> quoted advice\n\n" +
	"```go\n" +
	"func main() {\n" +
	"\tfmt.Println(\"a very long line of code that will not fit in forty columns\")\n" +
	"}\n" +
	"```\n\n" +
	"See [the board](https://example.com/board) or <https://example.com>.\n\n" +
	"---\n\n" +
	"done"

func mdLines(t *testing.T, text string, w int) []string {
	t.Helper()
	m := New(context.Background(), tempStore(t), "aviral")
	msg := bus.Message{ID: 1, Author: "aviral/captain-x", Text: text, Mentions: []string{"aviral/trooper-holotable-1"}}
	var out []string
	lines, _ := m.body(msg, w, false)
	for _, line := range lines {
		if lgw := ansi.StringWidth(line); lgw > w {
			t.Fatalf("line wider than %d (%d): %q", w, lgw, ansi.Strip(line))
		}
		out = append(out, strings.TrimRight(pillCaps.Replace(ansi.Strip(line)), " "))
	}
	return out
}

// Every markdown element, at 40 and 100 columns: headings bold without
// #, inline styles without their markers, lists with hanging indents, a
// quote bar, code kept verbatim and truncated, links with their URL, a rule.
func TestMarkdownEveryElement(t *testing.T) {
	t.Parallel()
	rule := func(w int) string { return strings.Repeat("─", w) }
	want := map[int][]string{
		40: {
			"Release plan",
			"",
			"Ship bold moves, careful ones, and go",
			"test ./... first. Ask",
			" @trooper-holotable-1  when stuck.",
			"",
			"• wrap bullets with a hanging indent so",
			"  the second line lines up under the",
			"  text",
			"• second",
			"",
			"1. first step",
			"2. second step, long enough to wrap at",
			"   forty columns for sure",
			"",
			"┃ quoted advice",
			"",
			"│ func main() {",
			"│     fmt.Println(\"a very long line of …",
			"│ }",
			"",
			"See the board",
			"(https://example.com/board) or",
			"https://example.com.",
			"",
			rule(40),
			"",
			"done",
		},
		100: {
			"Release plan",
			"",
			"Ship bold moves, careful ones, and go test ./... first. Ask  @trooper-holotable-1  when stuck.",
			"",
			"• wrap bullets with a hanging indent so the second line lines up under the text",
			"• second",
			"",
			"1. first step",
			"2. second step, long enough to wrap at forty columns for sure",
			"",
			"┃ quoted advice",
			"",
			"│ func main() {",
			"│     fmt.Println(\"a very long line of code that will not fit in forty columns\")",
			"│ }",
			"",
			"See the board (https://example.com/board) or https://example.com.",
			"",
			rule(100),
			"",
			"done",
		},
	}
	for _, w := range []int{40, 100} {
		got := mdLines(t, everyElement, w)
		if strings.Join(got, "\n") != strings.Join(want[w], "\n") {
			t.Errorf("at %d columns:\n%s\nwant:\n%s", w, strings.Join(got, "\n"), strings.Join(want[w], "\n"))
		}
	}
}

// The markers become styles: bold is bold, italic italic, code and links
// in their own colours, with no * or ` left in the text.
func TestMarkdownStyles(t *testing.T) {
	t.Parallel()
	m := New(context.Background(), tempStore(t), "aviral")
	msg := bus.Message{ID: 1, Author: "aviral", Text: "**b** *i* `c` [l](https://x.y)"}
	lines, _ := m.body(msg, 80, false)
	line := lines[0]
	for what, want := range map[string]string{
		"bold":   m.inkStyle(inkBold).Render("b"),
		"italic": m.inkStyle(inkItalic).Render("i"),
		"code":   m.inkStyle(inkCode).Render("c"),
		"link":   m.inkStyle(inkLink).Render("l"),
		"url":    m.inkStyle(inkMuted).Render("(https://x.y)"),
	} {
		if !strings.Contains(line, want) {
			t.Errorf("%s: %q lacks %q", what, line, want)
		}
	}
	if got := ansi.Strip(line); got != "b i c l (https://x.y)" {
		t.Errorf("text %q", got)
	}
}

// A plain message renders exactly as the plain wrap did: one styled run per
// line, mentions as pills.
func TestPlainMessageUnchanged(t *testing.T) {
	t.Parallel()
	m := New(context.Background(), tempStore(t), "aviral")
	msg := bus.Message{ID: 1, Author: "aviral", Text: "S02 kicking off: SQLite via modernc. @trooper-bus-store-1 you have it.\nsecond",
		Mentions: []string{"aviral/trooper-bus-store-1"}}
	var want []string
	for _, line := range wrapWords(msg.Text, 30, m.mentionCaps(msg)) {
		want = append(want, m.highlight(msg, line, m.pal.fg(m.pal.text)))
	}
	if got, _ := m.body(msg, 30, false); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("plain text changed:\n%q\nwant\n%q", got, want)
	}
}

// A mention inside a markdown paragraph, bold or not, is still a pill, in
// the main pane and in the thread pane.
func TestMarkdownKeepsMentionPills(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/trooper-x-1", Text: "here"})
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here too"})
	root := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-x",
		Text:     "# Heads up\n\n**over to @trooper-x-1** and `go test`\n\n- ask @aviral first",
		Mentions: []string{"aviral/trooper-x-1", "aviral"}})
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/captain-x", Text: "> again @trooper-x-1", Mentions: []string{"aviral/trooper-x-1"}})
	m := open(t, s, "aviral", 140, 40)
	selectSide(t, m, "# general")
	press(m, "enter", "G", "enter")
	_ = assertFrame(t, m, 140, 40)
	lines, _ := m.body(root, 60, false)
	body := strings.Join(lines, "\n")
	if !strings.Contains(body, m.mentionPill(false, "@trooper-x-1")) {
		t.Fatalf("the mention in bold lost its pill: %q", body)
	}
	if !strings.Contains(body, m.mentionPill(true, "@aviral")) {
		t.Fatalf("the self mention in a list item lost its pill: %q", body)
	}
	// Both panes draw them, the thread's quoted reply too.
	if main := mainColumn(m); !strings.Contains(main, " over to  @trooper-x-1  and go test") || !strings.Contains(main, "• ask  @aviral  first") {
		t.Fatalf("the main pane lost a pill:\n%s", main)
	}
	if main := mainColumn(m); strings.Contains(main, "**") || strings.Contains(main, "# Heads") || !strings.Contains(main, "Heads up") {
		t.Fatalf("markdown markers left in the main pane:\n%s", main)
	}
	if th := threadColumn(m); !strings.Contains(th, "Heads up") || !strings.Contains(th, "┃ again") {
		t.Fatalf("the thread pane does not render markdown:\n%s", th)
	}
}

// Broken markdown renders every word of its text and never panics.
func TestMalformedMarkdownKeepsText(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"```\nunclosed fence\n  still code":    "│ unclosed fence|│   still code",
		"stray ** here and *there":             "stray ** here and *there",
		"[broken](link and `tick":              "[broken](link and `tick",
		"**bold\n- list\n> q **":               "**bold|• list|┃ q **",
		"<b>raw</b> and <!-- c --> & \\* done": "<b>raw</b> and <!-- c --> & * done",
	} {
		if got := strings.Join(mdLines(t, text, 40), "|"); got != want {
			t.Errorf("%q rendered %q, want %q", text, got, want)
		}
	}
	for _, text := range []string{"", "\n\n", "*", "-", "1.", ">", "```", "#", "[", "|a|b|\n|-|-|", "\t\tcode", "- - -", "* * *\n1)\n2."} {
		for _, w := range []int{1, 2, 5, 40} {
			_ = mdLines(t, text, w)
		}
	}
}

// A long message shows its first rows and "▸ N more lines" until it is
// selected; selected, it shows in full with "▾ collapse", and the pane
// scrolls so all of it shows even near the bottom. e pins it either way.
func TestLongMessageCollapses(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	for i := range 12 {
		post(t, s, bus.PostInput{Channel: "general", Author: fmt.Sprintf("aviral/trooper-%d", i%2), Text: fmt.Sprintf("short %d", i)})
	}
	var rows []string
	for i := 1; i <= 20; i++ {
		rows = append(rows, fmt.Sprintf("row %02d", i))
	}
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-x", Text: strings.Join(rows, "\n")})
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/trooper-1", Text: "last"})
	m := open(t, s, "aviral", 120, 40)
	selectSide(t, m, "# general")
	press(m, "enter", "G")
	main := mainColumn(m)
	if !strings.Contains(main, "row 06") || strings.Contains(main, "row 07") || !strings.Contains(main, "▸ 14 more lines") {
		t.Fatalf("unselected, the long message is not collapsed:\n%s", main)
	}
	press(m, "k")
	_ = assertFrame(t, m, 120, 40)
	main = mainColumn(m)
	for _, r := range rows {
		if !strings.Contains(main, r) {
			t.Fatalf("selected, %q is not visible:\n%s", r, main)
		}
	}
	if !strings.Contains(main, "▾ collapse") || strings.Contains(main, "more lines") {
		t.Fatalf("selected, no collapse hint:\n%s", main)
	}
	// The next message's header follows a blank row.
	if start, end := m.mainStarts[m.mainCur], m.mainStarts[m.mainCur+1]-1; end-start != 22 || start < m.mainVP.YOffset() || end > m.mainVP.YOffset()+m.mainVP.Height() {
		t.Fatalf("the selected message is not wholly in view: %d..%d in %d+%d", start, end, m.mainVP.YOffset(), m.mainVP.Height())
	}
	// space pins it collapsed while selected, and again pins it open after
	// the cursor leaves.
	press(m, " ")
	if main = mainColumn(m); strings.Contains(main, "row 07") || !strings.Contains(main, "▸ 14 more lines") {
		t.Fatalf("e did not collapse it:\n%s", main)
	}
	press(m, " ", "j")
	if main = mainColumn(m); !strings.Contains(main, "row 20") || !strings.Contains(main, "▾ collapse") {
		t.Fatalf("pinned open, it collapsed when the cursor left:\n%s", main)
	}
	// The help overlay lists the key, from the keymap.
	if body, _ := m.helpBody(); !strings.Contains(ansi.Strip(strings.Join(body, "\n")), "expand or collapse a long message") {
		t.Fatal("the help lacks e")
	}
}
