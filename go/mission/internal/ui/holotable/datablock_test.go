package holotable

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

func cardLines(t *testing.T, msg bus.Message, w int, selected bool) []string {
	t.Helper()
	m := New(context.Background(), tempStore(t), "aviral")
	var out []string
	for _, line := range m.collapse(msg, w, look{selected: selected}) {
		if got := ansi.StringWidth(line); got > w {
			t.Fatalf("line wider than %d (%d): %q", w, got, ansi.Strip(line))
		}
		out = append(out, strings.TrimRight(ansi.Strip(line), " "))
	}
	return out
}

func jsonMsg(body string) bus.Message {
	return bus.Message{ID: 1, Author: "aviral/captain-x", Text: "status\n\n```json\n" + body + "\n```"}
}

func assertLines(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestDataBlockCard(t *testing.T) {
	msg := jsonMsg(`{"service":"bus-store","url":"https://example.com/a/very/long/deployment/url/that/runs/on","ready":true,"retries":3,"owner":null,"env":{"a":1,"b":2,"c":3},"steps":[1,2,3,4,5],"one":[1]}`)
	assertLines(t, cardLines(t, msg, 40, false), []string{
		"status",
		"",
		"service  bus-store",
		"url      https://example.com/a/very/lon…",
		"ready    true",
		"retries  3",
		"owner    null",
		"env      {3 keys}",
		"steps    [5 items]",
		"one      [1 item]",
	})
	assertLines(t, cardLines(t, msg, 100, false)[2:4], []string{
		"service  bus-store",
		"url      https://example.com/a/very/long/deployment/url/that/runs/on",
	})
}

func TestDataBlockTypedAndKeyWidth(t *testing.T) {
	msg := bus.Message{ID: 1, Text: "```json#sandbox@1\n{\"id\":\"sbx-123\",\"a_key_far_too_long_to_fit_in_a_third\":\"stopped\"}\n```"}
	assertLines(t, cardLines(t, msg, 30, false), []string{
		"sandbox@1",
		"id          sbx-123",
		"a_key_far…  stopped",
	})
}

func manyKeys(n int) string {
	var kv []string
	for i := range n {
		kv = append(kv, fmt.Sprintf(`"k%02d":%d`, i, i))
	}
	return "{" + strings.Join(kv, ",") + "}"
}

func TestDataBlockCollapsesUntilSelected(t *testing.T) {
	msg := jsonMsg(manyKeys(12))
	got := cardLines(t, msg, 40, false)
	if len(got) != 2+cardRows+1 || got[len(got)-1] != "▸ 4 more" || got[len(got)-2] != "k07  7" {
		t.Fatalf("collapsed card:\n%s", strings.Join(got, "\n"))
	}
	got = cardLines(t, msg, 40, true)
	want := []string{"status", "", "│ {"}
	for i := range 12 {
		sep := ","
		if i == 11 {
			sep = ""
		}
		want = append(want, fmt.Sprintf(`│   "k%02d": %d%s`, i, i, sep))
	}
	assertLines(t, got, append(want, "│ }", "▾ collapse"))

	nine := cardLines(t, jsonMsg(manyKeys(9)), 40, false)
	if nine[len(nine)-1] != "k08  8" {
		t.Fatalf("nine keys fit without a more row:\n%s", strings.Join(nine, "\n"))
	}
}

func TestDataBlockSelectedTruncatesLines(t *testing.T) {
	got := cardLines(t, jsonMsg(`{"note":"a long string value that does not fit in twenty"}`), 20, true)
	assertLines(t, got[2:], []string{"│ {", `│   "note": "a long…`, "│ }"})
}

func TestInvalidJSONStaysCode(t *testing.T) {
	for _, body := range []string{`{"a": 1,}`, `[1, 2]`, `{"a":1} {"b":2}`} {
		got := cardLines(t, jsonMsg(body), 40, false)
		assertLines(t, got, []string{"status", "", "│ " + body})
	}
}

func TestCheckAndProgressCards(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{`{"kind":"check","name":"go test","ok":true,"duration":"4.2s"}`, "✓ go test · 4.2s"},
		{`{"kind":"check","name":"go test","ok":false,"duration":1.1}`, "✗ go test · 1.1s"},
		{`{"kind":"progress","status":"working","summary":"wiring the store"}`, "◐ working · wiring the store"},
	} {
		assertLines(t, cardLines(t, jsonMsg(c.body), 40, false), []string{"status", "", c.want})
	}
	m := New(context.Background(), tempStore(t), "aviral")
	lines, _ := m.body(jsonMsg(`{"kind":"check","name":"go test","ok":false,"duration":"1s"}`), 40, false)
	if !strings.Contains(lines[2], m.pal.fg(m.pal.alert).Render("✗")) {
		t.Fatalf("a failed check is not red: %q", lines[2])
	}
	if lines, _ := m.body(jsonMsg(`{"kind":"check","name":"go test","ok":true,"duration":"1s"}`), 40, false); !strings.Contains(lines[2], m.pal.fg(m.pal.accent).Render("✓")) {
		t.Fatalf("a passed check is not green: %q", lines[2])
	}
	long := jsonMsg(`{"kind":"progress","status":"working","summary":"wiring the store into the holotable and then the ledger too"}`)
	assertLines(t, cardLines(t, long, 30, false)[2:], []string{"◐ working · wiring the store…"})
	assertLines(t, cardLines(t, long, 30, true)[2:], []string{
		"◐ working ·",
		"  wiring the store into the",
		"  holotable and then the",
		"  ledger too",
	})
}

func ledgerEvent(event, step, text string) bus.PostInput {
	return bus.PostInput{Channel: "m/bus-store/S02", Author: "aviral/captain-bus", Reserved: true,
		Text:   event + ": " + text,
		Labels: map[string]string{"kind": "event", "step": step, "mission.event": event}}
}

func TestLedgerEventCards(t *testing.T) {
	for _, c := range []struct{ event, text, want string }{
		{"completed", "tests green", "✓ completed · tests green"},
		{"failed", "go test ./... exited 1", "✗ failed · go test ./... exited 1"},
		{"claimed", "trooper-bus-1 claimed S02", "◐ claimed · trooper-bus-1 claimed S02"},
		{"stopped", "bus-store/S02 stopped", "■ stopped · bus-store/S02 stopped"},
	} {
		in := ledgerEvent(c.event, "S02", c.text)
		msg := bus.Message{ID: 1, Text: in.Text, Labels: in.Labels}
		assertLines(t, cardLines(t, msg, 60, false), []string{c.want})
	}
	verdict := bus.Message{ID: 1, Text: "all **good**", Labels: map[string]string{"kind": "verdict", "verdict": "fail",
		"evidence.1.path": "/tmp/a", "evidence.1.sha256": "x", "evidence.2.path": "/tmp/b", "evidence.2.sha256": "y"}}
	assertLines(t, cardLines(t, verdict, 40, false), []string{"✗ verdict fail · 2 evidence", "all good"})
}

func TestLedgerFailureCardInInbox(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	in := ledgerEvent("failed", "S02", "go test ./internal/... exited 1 after the store migration broke three tests")
	in.Channel, in.Mentions = "ops", []string{"aviral"}
	in.Labels["mission.reason"] = bus.ReasonFailure
	post(t, s, in)
	for _, w := range []int{100, 160} {
		m := open(t, s, "aviral", w, 30)
		press(m, "gi")
		frame := strings.Join(assertFrame(t, m, w, 30), "\n")
		if !strings.Contains(frame, "✗ failed ·") || !strings.Contains(frame, "go test ./internal/") || strings.Contains(frame, "failed: go test") {
			t.Fatalf("no failure card at %d columns:\n%s", w, frame)
		}
	}
}

func TestDataBlockCardInFrame(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "report\n\n```json\n" + manyKeys(12) + "\n```"})
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "after"})
	m := open(t, s, "aviral", 120, 45)
	selectSide(t, m, "# general")
	press(m, "enter")
	frame := strings.Join(assertFrame(t, m, 120, 45), "\n")
	if !strings.Contains(frame, "k07  7") || !strings.Contains(frame, "▸ 4 more") || strings.Contains(frame, `"k00"`) {
		t.Fatalf("unselected card:\n%s", frame)
	}
	press(m, "k")
	frame = strings.Join(assertFrame(t, m, 120, 45), "\n")
	if !strings.Contains(frame, `"k11": 11`) || strings.Contains(frame, "▸ 4 more") {
		t.Fatalf("selected card:\n%s", frame)
	}
}

func TestCardsFitNarrowPanes(t *testing.T) {
	msgs := []bus.Message{
		jsonMsg(manyKeys(12)),
		jsonMsg(`{"kind":"check","name":"go test","ok":true,"duration":"4.2s"}`),
		{ID: 1, Text: "failed: boom", Labels: map[string]string{"kind": "event", "mission.event": "failed"}},
	}
	for _, msg := range msgs {
		for w := 1; w <= 12; w++ {
			cardLines(t, msg, w, false)
			cardLines(t, msg, w, true)
		}
	}
}
