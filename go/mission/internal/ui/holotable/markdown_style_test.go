package holotable

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

const styledElements = everyElement + "\n\n" +
	"- [ ] write the renderer\n- [x] pick the colours\n\n" +
	"1. [x] ordered\n2. plain\n\n" +
	"| Step | Owner | Minutes |\n|:--|:-:|--:|\n" +
	"| **S01** renders tables and wraps the long cells | @trooper-holotable-1 | 42 |\n" +
	"| `S02` | [docs](https://example.com/d) | 7 |\n\n" +
	"    indented code\n\n" +
	"```diff\n-old\n+new\n```\n\n" +
	"Run `mission read @trooper-holotable-1` for @trooper-holotable-1."

func styledBody(t *testing.T, dark bool, text string, w int) []string {
	t.Helper()
	m := New(context.Background(), tempStore(t), "aviral")
	m.dark, m.pal = dark, newPalette(dark)
	lines, _ := m.body(bus.Message{ID: 1, Author: "aviral/captain-x", Text: text, Mentions: []string{"aviral/trooper-holotable-1"}}, w, true)
	for _, line := range lines {
		if got := ansi.StringWidth(line); got > w {
			t.Errorf("%d columns in a pane of %d: %q", got, w, ansi.Strip(line))
		}
	}
	return lines
}

func TestMarkdownGoldens(t *testing.T) {
	t.Parallel()
	for _, theme := range []string{"dark", "light"} {
		for _, w := range []int{40, 100} {
			got := strings.ReplaceAll(strings.Join(styledBody(t, theme == "dark", styledElements, w), "\n")+"\n", "\x1b", "␛")
			path := filepath.Join("testdata", fmt.Sprintf("markdown-%s-%d.golden", theme, w))
			if os.Getenv("UPDATE_GOLDEN") != "" {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s changed; UPDATE_GOLDEN=1 accepts:\n%s", path, got)
			}
		}
	}
}

func paletteColors(v reflect.Value, into map[string]bool) {
	for i := range v.NumField() {
		switch f := v.Field(i); f.Kind() {
		case reflect.Struct:
			paletteColors(f, into)
		case reflect.Interface:
			into[rgbParams(f)] = true
		}
	}
}

func rgbParams(v reflect.Value) string {
	c := v.Elem()
	return fmt.Sprintf("%d;%d;%d", c.FieldByName("R").Uint(), c.FieldByName("G").Uint(), c.FieldByName("B").Uint())
}

const hostile = "\x1b[31mred\x1b[m \x1b[2J\x1b[H\x1b]52;c;aGk=\x07\x1b]0;title\x1b\\\x1bPq\x1b\\\x1bc\u009b31mc1\u0085 \xff\x00 end"

func TestMarkdownColoursAreThePalettes(t *testing.T) {
	t.Parallel()
	rgb := regexp.MustCompile(`[34]8;2;(\d+;\d+;\d+)`)
	code := "```go\n// c\nfunc F(a int) (string, error) { return \"x\\n\", nil + 0x1f }\n```\n" +
		"```python\n@dec\nclass A:\n    def f(self): return f\"{1}\" and None\n```\n```yaml\na: &b true\n```\n```html\n<a href=\"x\">&amp;</a>\n```\n```diff\n@@ -1 +1 @@\n-a\n+b\n```\n"
	for _, dark := range []bool{true, false} {
		allowed := map[string]bool{}
		paletteColors(reflect.ValueOf(newPalette(dark)), allowed)
		out := strings.Join(styledBody(t, dark, styledElements+"\n\n"+code+hostile, 80), "\n")
		for _, seq := range regexp.MustCompile(`\x1b\[([0-9;]*)m`).FindAllStringSubmatch(out, -1) {
			for _, c := range rgb.FindAllStringSubmatch(seq[1], -1) {
				if !allowed[c[1]] {
					t.Errorf("dark %v: %s is not a palette colour", dark, c[1])
				}
			}
			if rest := rgb.ReplaceAllString(seq[1], ""); regexp.MustCompile(`(^|;)([349]\d|10\d)(;|$)`).MatchString(rest) {
				t.Errorf("dark %v: terminal colour %q", dark, seq[1])
			}
		}
	}
}

func TestHostileMessagesAreSafe(t *testing.T) {
	t.Parallel()
	ours := regexp.MustCompile(`\x1b\[[0-9;]*m|\x1b\]8;[^\x07\x1b]*(?:\x07|\x1b\\)`)
	inputs := []string{
		hostile,
		"```\n" + hostile,
		"```go\n" + hostile + "\n```",
		"`" + hostile + "`",
		"|a|b|\n|-|-|\n|" + hostile + "|\x1b[5m|",
		"[x](https://e.com/\x1b]52;c;aGk=\x07) [y](javascript:alert) <https://e.com/\x1b[2J>",
		"\x1b]52;c;never closed",
		"\x1b",
		"```\nunclosed " + strings.Repeat("x", 5000),
		strings.Repeat("> ", 2000) + "deep",
		strings.Repeat("- ", 2000) + "deep",
		strings.Repeat("[", 20000),
		strings.Repeat("*a_", 20000),
		strings.Repeat("word ", 50000),
		"```go\n" + strings.Repeat("func f() {}\n", 20000) + "```",
		"|" + strings.Repeat("a|", 300) + "\n|" + strings.Repeat("-|", 300) + "\n|" + strings.Repeat("b|", 300),
	}
	for i, in := range inputs {
		for _, w := range []int{1, 7, 80} {
			start := time.Now()
			out := strings.Join(styledBody(t, true, in, w), "\n")
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("input %d at %d columns took %s", i, w, d)
			}
			if rest := ours.ReplaceAllString(out, ""); strings.ContainsFunc(rest, hidden) {
				t.Errorf("input %d at %d columns leaks a control character: %.200q", i, w, rest)
			}
			if strings.Contains(out, "javascript:alert\x1b") || strings.Contains(out, "]8;;javascript") {
				t.Errorf("input %d links to a script", i)
			}
		}
	}
	if got := ansi.Strip(strings.Join(styledBody(t, true, "ok \x1b[31mred\x1b[m \x1b]52;c;aGk=\x07done", 80), "\n")); got != "ok red done" {
		t.Errorf("the text around the escapes is %q", got)
	}
}

func TestPlainPostsKeepEveryRow(t *testing.T) {
	t.Parallel()
	m := New(context.Background(), tempStore(t), "aviral")
	for _, text := range []string{"one", "a\n\n\nb", "two   spaces\tand a tab", "2 * 3 * 4 < 5 & 6 > 1", "snake_case_name",
		`C:\dir\x`, "https://example.com/a_b_c", strings.Repeat("long line ", 20) + "\n\n\n\nend"} {
		msg := bus.Message{ID: 1, Author: "aviral", Text: text}
		var want []string
		for _, line := range wrapWords(text, 30) {
			want = append(want, m.pal.fg(m.pal.text).Render(line))
		}
		if got, _ := m.body(msg, 30, false); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%q rendered\n%q\nwant\n%q", text, got, want)
		}
	}
}

func TestMentionsInCodeAreLiteral(t *testing.T) {
	t.Parallel()
	m := New(context.Background(), tempStore(t), "aviral")
	pill := m.mentionPill(false, "@trooper-x-1")
	for text, want := range map[string]int{
		"ask @trooper-x-1":                         1,
		"ask **@trooper-x-1**":                     1,
		"run `read @trooper-x-1` now":              0,
		"```\n@trooper-x-1\n```":                   0,
		"```bash\nread @trooper-x-1\n```":          0,
		"`@trooper-x-1` is @trooper-x-1":           1,
		"|a|\n|-|\n|@trooper-x-1 `@trooper-x-1`|":  1,
		"# @trooper-x-1\n\n    @trooper-x-1 as is": 1,
	} {
		msg := bus.Message{ID: 1, Author: "aviral", Text: text, Mentions: []string{"aviral/trooper-x-1"}}
		lines, _ := m.body(msg, 60, false)
		out := strings.Join(lines, "\n")
		if got := strings.Count(out, pill); got != want {
			t.Errorf("%q draws %d pills, want %d: %q", text, got, want, out)
		}
		if got := strings.Count(ansi.Strip(out), "@trooper-x-1"); got != strings.Count(text, "@trooper-x-1") {
			t.Errorf("%q lost a mention: %q", text, ansi.Strip(out))
		}
	}
	msg := bus.Message{ID: 1, Channel: "m/bus/S01", Author: "aviral/captain-bus", Text: "@trooper-bus-s01-1 run `ask @trooper-bus-s01-1`", Mentions: []string{"aviral/trooper-bus-s01-1"}}
	m.view = view{kind: entryChannel, path: msg.Channel}
	lines, _ := m.body(msg, 80, false)
	if got := ansi.Strip(strings.Join(lines, "\n")); !strings.Contains(got, "ask @trooper-bus-s01-1") {
		t.Errorf("code in a crew channel is rewritten: %q", got)
	}
}

func TestRawTextFoldAndYank(t *testing.T) {
	s := tempStore(t)
	text := "# Title\n\n**bold** and `code`\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n- one\n- two\n- three"
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-x", Text: text})
	m := open(t, s, "aviral", 120, 40)
	selectSide(t, m, "# general")
	press(m, "enter")
	if main := mainColumn(m); strings.Contains(main, "**bold**") || !strings.Contains(main, "▾ collapse") {
		t.Fatalf("not rendered and open while selected:\n%s", main)
	}
	press(m, "z", "a")
	if main := mainColumn(m); !strings.Contains(main, "more lines") || strings.Contains(main, "three") {
		t.Fatalf("za did not fold it:\n%s", main)
	}
	press(m, "z", "a")
	if main := mainColumn(m); !strings.Contains(main, "three") {
		t.Fatalf("za did not unfold it:\n%s", main)
	}
	press(m, "z", "r")
	_ = assertFrame(t, m, 120, 40)
	if main := mainColumn(m); !strings.Contains(main, "**bold** and `code`") || !strings.Contains(main, "|---|---|") || !strings.Contains(main, "# Title") {
		t.Fatalf("zr does not show the raw text:\n%s", main)
	}
	press(m, "z", "r")
	if main := mainColumn(m); strings.Contains(main, "**bold**") {
		t.Fatalf("zr again does not render it:\n%s", main)
	}
	if got, want := collectRaw(m, m.key(keyMsgs("Y")[0])), ansi.SetSystemClipboard(text); got != want {
		t.Fatalf("Y yanked %q, want %q", got, want)
	}
}

func TestEveryViewRendersMarkdown(t *testing.T) {
	text := "**loud** @aviral\n\n| a | b |\n|---|---|\n| 1 | 2 |"
	for _, v := range []struct {
		name string
		view view
		keys []string
	}{
		{"inbox", view{kind: entryInbox}, nil},
		{"Tags", view{kind: entryThreads}, nil},
		{"channel", view{kind: entryChannel, path: "ops"}, nil},
		{"thread", view{kind: entryChannel, path: "ops"}, []string{"enter"}},
	} {
		s := tempStore(t)
		post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
		root := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain-x", Mentions: []string{"aviral"}, Text: text})
		post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain-x", Re: root.ID, Mentions: []string{"aviral"}, Text: text})
		post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain-x", Mentions: []string{"aviral"}, Reserved: true,
			Labels: map[string]string{"mission.reason": bus.ReasonDecision}, Text: text})
		m := open(t, s, "aviral", 140, 40)
		drain(m, m.goView(v.view))
		press(m, v.keys...)
		_ = assertFrame(t, m, 140, 40)
		pane := mainColumn(m)
		if v.name == "thread" {
			pane = threadColumn(m)
		}
		if !strings.Contains(pane, "loud") || strings.Contains(pane, "**loud**") || strings.Contains(pane, "|---|") || !strings.Contains(pane, "─  ─") {
			t.Errorf("%s does not render Markdown:\n%s", v.name, pane)
		}
	}
}
