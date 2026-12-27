package holotable

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

// fakeOpener points MISSION_OPEN at a script that copies the path it is
// given; it returns where the copy lands. The cache goes to a temp dir.
func fakeOpener(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	got := filepath.Join(dir, "opened")
	script := filepath.Join(dir, "open")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncp \"$1\" "+got+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MISSION_OPEN", script)
	return got
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// selectText moves the main cursor to the message whose text has text.
func selectText(t *testing.T, m *Model, text string) bus.Message {
	t.Helper()
	for i, it := range m.items {
		if strings.Contains(it.msg.Text, text) {
			drain(m, m.moveBy(i-m.mainCur))
			return it.msg
		}
	}
	t.Fatalf("no message has %q", text)
	return bus.Message{}
}

func chipRowsOf(frame []string) []string {
	var rows []string
	for _, r := range frame {
		if strings.Contains(r, chipGlyph) {
			rows = append(rows, r)
		}
	}
	return rows
}

func TestAttachmentChipsFitAndWrap(t *testing.T) {
	for _, size := range [][2]int{{40, 20}, {100, 30}} {
		s := tempStore(t)
		if err := SeedDemo(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "three files", Attachments: []bus.AttachmentInput{
			{Name: "build.log", Data: bytes.Repeat([]byte("x"), 2048)},
			{Name: "screenshot-after.png", Data: []byte("png")},
			{Name: "report.json", Data: []byte("{}")},
		}})
		m := open(t, s, DemoUser, size[0], size[1])
		press(m, "G")
		frame := assertFrame(t, m, size[0], size[1])
		rows := chipRowsOf(frame)
		if n := strings.Count(strings.Join(rows, "\n"), chipGlyph); n < 3 {
			t.Fatalf("%v: %d chips on screen:\n%s", size, n, strings.Join(frame, "\n"))
		}
		all := strings.Join(rows, "\n")
		for _, want := range []string{"📎 build.log · 2 KB", "📎 screenshot-after.png · 3 B", "📎 report.json · 2 B"} {
			if !strings.Contains(all, want) {
				t.Fatalf("%v: no %q in the chip rows:\n%s", size, want, all)
			}
		}
		if size[0] == 40 && len(rows) < 2 {
			t.Fatalf("40 columns: the three chips did not wrap:\n%s", all)
		}
	}
}

func TestGfOpensTheStoredBytes(t *testing.T) {
	got := fakeOpener(t)
	m := seeded(t, 120, 40)
	msg := selectText(t, m, "Tape is up")
	if len(msg.Attachments) != 2 {
		t.Fatalf("the demo tape post has %d attachments", len(msg.Attachments))
	}
	press(m, " O")
	if m.picking == nil || !strings.Contains(statusRow(m), "1 s01-80x24.png  2 s01.tape") {
		t.Fatalf("space O on two files shows no picker: %q", statusRow(m))
	}
	press(m, "2")
	if want := demoFiles()[1].Data; !bytes.Equal(readFile(t, got), want) {
		t.Fatalf("the opener got %q, want %q", readFile(t, got), want)
	}
	if !strings.Contains(statusRow(m), "opened s01.tape") {
		t.Fatalf("no notice: %q", statusRow(m))
	}

	press(m, " O", "esc")
	if m.picking != nil {
		t.Fatal("esc left the picker open")
	}

	press(m, " yp", "1")
	path, ok := strings.CutPrefix(m.flash, "yanked ")
	if !ok || !bytes.Equal(readFile(t, path), demoFiles()[0].Data) {
		t.Fatalf("ya yanked %q", m.flash)
	}
}

func TestClickOnAChipViewsIt(t *testing.T) {
	m := seeded(t, 120, 40)
	selectText(t, m, "Weekly")
	clickOn(t, m, "s01.tape")
	if m.viewer == nil || m.viewer.file.Name != "s01.tape" || !strings.Contains(strings.Join(plain(m), "\n"), "Set Width 1200") {
		t.Fatalf("the click did not view s01.tape:\n%s", strings.Join(plain(m), "\n"))
	}
	press(m, "esc")
	if !strings.Contains(m.items[m.mainCur].msg.Text, "Tape is up") {
		t.Fatalf("the click selected %q", m.items[m.mainCur].msg.Text)
	}
}

func TestViewerOOpensTheFile(t *testing.T) {
	got := fakeOpener(t)
	m := seeded(t, 120, 40)
	selectText(t, m, "Tape is up")
	press(m, " v", "2")
	if m.viewer == nil || m.viewer.file.Name != "s01.tape" {
		t.Fatalf("space v did not view s01.tape: %v", m.viewer)
	}
	press(m, "o")
	if want := demoFiles()[1].Data; !bytes.Equal(readFile(t, got), want) {
		t.Fatalf("o in the viewer opened %q, want %q", readFile(t, got), want)
	}
}

func TestAttachCommandPostsFiles(t *testing.T) {
	m := seeded(t, 120, 40)
	file := filepath.Join(t.TempDir(), "run.log")
	data := []byte("boot ok\nall green\n")
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}

	press(m, "i", "/attach "+filepath.Dir(file)+"/nope.log", "enter")
	if !strings.Contains(statusRow(m), "✗ /attach") || m.composer.Value() != "/attach "+filepath.Dir(file)+"/nope.log" {
		t.Fatalf("a missing file: notice %q, draft %q", statusRow(m), m.composer.Value())
	}

	m.composer.SetValue("")
	press(m, "/attach "+file, "enter")
	if m.composer.Value() != "" || len(m.drafts[m.mainKey].files) != 1 {
		t.Fatalf("/attach: draft %q, files %d", m.composer.Value(), len(m.drafts[m.mainKey].files))
	}
	if frame := strings.Join(plain(m), "\n"); !strings.Contains(frame, "📎 run.log · 18 B  space X") {
		t.Fatalf("the dock shows no pending chip:\n%s", frame)
	}
	press(m, "see logs", "enter")
	msgs, err := m.store.Read(context.Background(), bus.ReadFilter{Channel: "general", Text: "see logs"})
	if err != nil || len(msgs) != 1 {
		t.Fatalf("read: %v, %d messages", err, len(msgs))
	}
	want, _ := bus.PrepareAttachments([]bus.AttachmentInput{{Name: "run.log", Data: data}})
	if a := msgs[0].Attachments; len(a) != 1 || a[0].Name != want[0].Name || a[0].SHA256 != want[0].SHA256 || a[0].Size != want[0].Size {
		t.Fatalf("posted attachments %+v, want %+v", a, want)
	}
	if d := m.drafts[m.mainKey]; d != nil && len(d.files) != 0 {
		t.Fatal("the sent files stayed on the draft")
	}

	press(m, "/attach "+file, "enter", "esc", " X")
	if d := m.drafts[m.mainKey]; d != nil && len(d.files) != 0 {
		t.Fatal("space X did not drop the pending file")
	}
}

func TestAttachCompletesPaths(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"logs/a.log", "notes.md", "nothing.txt"} {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), nil, 0o644)
	}
	m := seeded(t, 120, 40)
	press(m, "i", "/attach "+dir+"/lo")
	if m.comp == nil || len(m.comp.cands) != 1 || m.comp.cands[0].insert != dir+"/logs/" {
		t.Fatalf("completion %+v", m.comp)
	}
	press(m, "tab")
	if m.composer.Value() != "/attach "+dir+"/logs/" {
		t.Fatalf("tab completed to %q", m.composer.Value())
	}
}
