package holotable

import (
	"context"
	"fmt"
	"image/color"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"mission.local/prototype/internal/ports/bus"
)

func env(kv ...string) func(string) string {
	vars := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		vars[kv[i]] = kv[i+1]
	}
	return func(k string) string { return vars[k] }
}

func assertGlyphs(t *testing.T, what string, frame []string) {
	t.Helper()
	for _, r := range strings.Join(frame, "") {
		if unicode.Is(unicode.Co, r) {
			t.Errorf("%s: private-use U+%04X", what, r)
		}
		if a, b := ansi.StringWidth(string(r)), uniseg.StringWidth(string(r)); a != b {
			t.Errorf("%s: %q is %d columns to holotable and %d to Unicode 15 tables", what, r, a, b)
		}
	}
}

func viewerFiles(t *testing.T) []bus.AttachmentInput {
	quad, err := os.ReadFile("testdata/quad.png")
	if err != nil {
		t.Fatal(err)
	}
	pdf := "%PDF-1.4\n1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj\n" +
		"3 0 obj << /Type /Page /Parent 2 0 R >> endobj\n4 0 obj << /Title (Quarterly plan) >> endobj\n%%EOF\n"
	code := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"a line long enough that it has to wrap on a phone screen somewhere\")\n}\n"
	return []bus.AttachmentInput{
		{Name: "quad.png", Data: quad},
		{Name: "main.go", Data: []byte(code)},
		{Name: "notes.md", Data: []byte("# Plan\n\n- **ship** the viewer\n- then `unfurls`\n")},
		{Name: "data.json", Data: []byte(`{"a":1,"b":[true,null]}`)},
		{Name: "table.csv", Data: []byte("name,size\nbuild.log,2048\nreport.json,2\n")},
		{Name: "doc.pdf", Data: []byte(pdf)},
		{Name: "blob.bin", Data: []byte{0, 1, 2, 0xff, 'A'}},
		{Name: "table.tsv", Data: []byte("k\tv\nalpha\t1\n")},
	}
}

func TestAttachmentViewerFrames(t *testing.T) {
	want := map[string][]string{
		"quad.png":  {"▀▀", "2×4 · 96 B"},
		"main.go":   {"1  package main", "5  func main() {"},
		"notes.md":  {"Plan", "ship the viewer", "then unfurls"},
		"data.json": {`2    "a": 1,`, "4      true,"},
		"table.csv": {"name", "build.log", "report.json", "──"},
		"doc.pdf":   {"PDF 1.4", "Quarterly plan", "pages", "o opens it in the default app"},
		"blob.bin":  {"blob.bin", "application/octet-stream", "00000000  00 01 02 ff 41", "....A", "o opens it in the default app"},
		"table.tsv": {"alpha", "──"},
	}
	for _, size := range [][2]int{{120, 40}, {50, 30}} {
		s := tempStore(t)
		if err := SeedDemo(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		files := viewerFiles(t)
		post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "every kind of file", Attachments: files})
		m := open(t, s, DemoUser, size[0], size[1], WithGraphics(env("COLORTERM", "truecolor"), nil))
		selectText(t, m, "every kind of file")
		for i, f := range files {
			press(m, " v")
			if !strings.Contains(statusRow(m), "view:") && !strings.Contains(frameText(m), "View which file?") {
				t.Fatalf("%v: gv shows no picker: %q", size, statusRow(m))
			}
			press(m, fmt.Sprint(i+1))
			if m.viewer == nil || m.viewer.file.Name != f.Name {
				t.Fatalf("%v: %d did not view %s", size, i+1, f.Name)
			}
			frame := assertFrame(t, m, size[0], size[1])
			text := strings.Join(plain(m), "\n")
			for _, w := range want[f.Name] {
				if !strings.Contains(text, w) {
					t.Errorf("%v %s: no %q in\n%s", size, f.Name, w, text)
				}
			}
			assertGlyphs(t, fmt.Sprint(size, f.Name), frame)
			if size[0] < 60 && f.Name == "main.go" && !regexp.MustCompile(`\n {4,}as to wrap`).MatchString(text) {
				t.Errorf("%v: the long line does not wrap under a blank gutter:\n%s", size, text)
			}
			if size[0] < 60 && !strings.HasPrefix(plain(m)[0], " ‹ "+f.Name) {
				t.Errorf("%v %s: a phone shows the viewer as a sheet under ‹: %q", size, f.Name, plain(m)[0])
			}
			press(m, "esc")
			if m.viewer != nil {
				t.Fatalf("%v: q left the viewer open", size)
			}
		}
	}
}

func TestViewerScrollsLongFiles(t *testing.T) {
	s := tempStore(t)
	var b strings.Builder
	for i := range 200 {
		fmt.Fprintf(&b, "line %d\n", i+1)
	}
	post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "long", Attachments: []bus.AttachmentInput{{Name: "long.txt", Data: []byte(b.String())}}})
	m := open(t, s, DemoUser, 100, 30)
	press(m, " v")
	text := strings.Join(plain(m), "\n")
	if !strings.Contains(text, "1–28 of 200") || strings.Contains(text, "line 29\n") {
		t.Fatalf("first page:\n%s", text)
	}
	press(m, "j", "ctrl+d")
	if m.viewer.off != 15 || !strings.Contains(strings.Join(plain(m), "\n"), "16–43 of 200") {
		t.Fatalf("j then ctrl+d: off %d", m.viewer.off)
	}
	press(m, "G")
	if !strings.Contains(strings.Join(plain(m), "\n"), "200  line 200") {
		t.Fatal("G does not reach the last line")
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: 10, Y: 10})
	if m.viewer.off != 169 {
		t.Fatalf("wheel up: off %d", m.viewer.off)
	}
	press(m, "esc")
	if m.viewer != nil {
		t.Fatal("esc left the viewer open")
	}
}

func TestHalfBlockRendering(t *testing.T) {
	data, err := os.ReadFile("testdata/quad.png")
	if err != nil {
		t.Fatal(err)
	}
	img, err := decodeImage(data)
	if err != nil {
		t.Fatal(err)
	}
	rows := halfBlocks(img, 2, 2, color.RGBA{0x28, 0x28, 0x28, 0xff})
	want := []string{
		"\x1b[38;2;255;0;0;48;2;0;255;0m▀\x1b[38;2;0;0;255;48;2;255;255;255m▀\x1b[m",
		"\x1b[38;2;0;0;0;48;2;40;40;40m▀\x1b[38;2;255;255;0;48;2;128;128;128m▀\x1b[m",
	}
	if len(rows) != 2 || rows[0] != want[0] || rows[1] != want[1] {
		t.Fatalf("half blocks = %q", rows)
	}
	if w, h := fitCells(img, 40, 10); w != 10 || h != 10 {
		t.Fatalf("a 2x4 image in 40x10 cells is %dx%d, want 10x10: a cell is one pixel wide and two high", w, h)
	}
	if w, h := fitCells(img, 2, 10); w != 2 || h != 2 {
		t.Fatalf("a 2x4 image 2 cells wide is %dx%d", w, h)
	}
	if got := ansi.StringWidth(halfBlocks(img, 40, 3, color.Black)[0]); got != 3 {
		t.Fatalf("3 rows of a 2x4 image are %d wide", got)
	}
}

type fakeUnfurler struct {
	mu    sync.Mutex
	cards map[string]bus.Unfurl
	calls map[string]int
}

func (f *fakeUnfurler) Unfurl(_ context.Context, url string) (bus.Unfurl, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[url]++
	c, ok := f.cards[url]
	if !ok {
		return bus.Unfurl{URL: url, Kind: bus.UnfurlNone}, fmt.Errorf("no preview")
	}
	return c, nil
}

const (
	prURL     = "https://github.com/aviralmansingka/dotfiles/pull/775"
	linearURL = "https://linear.app/mission/issue/MIS-42/unfurl-linear-links"
	slackURL  = "https://acme.slack.com/archives/C0OPS/p1700000000000200"
	pageURL   = "https://charm.sh/blog/v2"
)

func demoCards() *fakeUnfurler {
	return &fakeUnfurler{calls: map[string]int{}, cards: map[string]bus.Unfurl{
		prURL: {URL: prURL, Kind: bus.UnfurlGitHub, Site: "GitHub · aviralmansingka/dotfiles #775", Title: "holotable: rich content",
			State: "open", Author: "aviral", Description: "pull request",
			Fields: []bus.UnfurlField{{Key: "ci", Value: "passing"}, {Key: "review", Value: "approved"}}},
		linearURL: {URL: linearURL, Kind: bus.UnfurlLinear, Site: "Linear · MIS-42 · Mission", Title: "Unfurl Linear links",
			State: "In Progress", Fields: []bus.UnfurlField{{Key: "assignee", Value: "Aviral"}, {Key: "priority", Value: "High"}}},
		slackURL: {URL: slackURL, Kind: bus.UnfurlSlack, Site: "Slack · #ops", Title: "Deploy is green", Description: "all regions", Author: "aviral/captain-ops"},
		pageURL:  {URL: pageURL, Kind: bus.UnfurlGeneric, Site: "Charm", Title: "Bubble Tea v2", Description: "A framework for terminal apps."},
	}}
}

func TestLinkUnfurlCards(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {50, 34}} {
		s := tempStore(t)
		post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "review " + prURL + " and " + linearURL})
		post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "see " + slackURL + " " + pageURL + " https://gone.example/x"})
		f := demoCards()
		m := open(t, s, DemoUser, size[0], size[1], WithUnfurler(f))
		frame := assertFrame(t, m, size[0], size[1])
		text := strings.Join(plain(m), "\n")
		for _, want := range []string{"┃ GitHub · aviralmansingka", "┃ holotable: rich content", "● open · aviral · ✓ CI passing · approved",
			"┃ Linear · MIS-42", "● In Progress · Aviral · High priority", "┃ Slack · #ops", "┃ captain-ops", "Deploy is green all regions",
			"┃ Charm", "┃ Bubble Tea v2", "┃ A framework for terminal apps."} {
			if size[0] < 60 {
				want = ansi.Truncate(want, 20, "")
			}
			if !strings.Contains(text, want) {
				t.Errorf("%v: no %q in\n%s", size, want, text)
			}
		}
		if strings.Contains(text, "gone.example") && strings.Contains(text, "┃ https://gone") {
			t.Errorf("%v: a link with no preview draws a card", size)
		}
		assertGlyphs(t, fmt.Sprint(size), frame)
		press(m, "j", "k", "G")
		for u, n := range f.calls {
			if n != 1 {
				t.Errorf("%v: %s unfurled %d times; the model keeps the cards it has", size, u, n)
			}
		}
	}
}

func TestRemovePreviewPersists(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "review " + prURL})
	msg := post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "and " + pageURL})
	m := open(t, s, DemoUser, 120, 40, WithUnfurler(demoCards()))
	selectText(t, m, "and "+pageURL)
	press(m, " x")
	text := strings.Join(plain(m), "\n")
	if strings.Contains(text, "┃ Charm") || !strings.Contains(text, "┃ GitHub") || !strings.Contains(statusRow(m), "preview removed") {
		t.Fatalf("x removed the wrong previews:\n%s", text)
	}
	hidden, err := s.(bus.UnfurlHider).HiddenUnfurls(context.Background(), []int64{msg.ID})
	if err != nil || !hidden[msg.ID] {
		t.Fatalf("the removal is not stored: %v %v", hidden, err)
	}
	m = open(t, s, DemoUser, 120, 40, WithUnfurler(demoCards()))
	if text := strings.Join(plain(m), "\n"); strings.Contains(text, "┃ Charm") || !strings.Contains(text, "┃ GitHub") {
		t.Fatalf("a removed preview came back:\n%s", text)
	}
	selectText(t, m, "review")
	press(m, " x")
	if strings.Contains(strings.Join(plain(m), "\n"), "┃ GitHub") {
		t.Fatal("x on the second message kept its card")
	}
	m = open(t, s, DemoUser, 120, 40)
	if strings.Contains(strings.Join(plain(m), "\n"), "┃") {
		t.Fatal("no unfurler (--no-unfurl) still draws cards")
	}
}
