package holotable

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

func TestLabelKeyTogglesALabelPill(t *testing.T) {
	ctx := context.Background()
	s := tempStore(t)
	msg := post(t, s, bus.PostInput{Channel: "general", Author: "bo", Text: "ready for review", Labels: map[string]string{"kind": "ask"}})
	m := open(t, s, "ana", 100, 24)
	labels := func() string {
		t.Helper()
		got, err := s.Read(ctx, bus.ReadFilter{Thread: msg.ID})
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(got[0].Labels)
	}
	press(m, " L")
	if m.mode != ModeLabel || !strings.Contains(strings.Join(plain(m), "\n"), "label toggle a label on message") {
		t.Fatalf("L: mode %v:\n%s", m.mode, strings.Join(plain(m), "\n"))
	}
	press(m, "blocked", "enter")
	if m.mode != ModeNormal || labels() != "map[blocked: kind:ask]" {
		t.Fatalf("labels after L blocked = %s, mode %v", labels(), m.mode)
	}
	frame := strings.Join(assertFrame(t, m, 100, 24), "\n")
	if !strings.Contains(frame, "ready for review  ▐kind=ask▌ ▐blocked▌") {
		t.Fatalf("no blocked pill:\n%s", frame)
	}
	press(m, " L", "kind=decision", "enter")
	press(m, " L", "blocked", "enter")
	if labels() != "map[kind:decision]" {
		t.Fatalf("labels after toggling = %s", labels())
	}
	press(m, " L", "two words", "enter")
	if labels() != "map[kind:decision]" || !strings.Contains(m.flash, "label key") {
		t.Fatalf("a bad label: %s, flash %q", labels(), m.flash)
	}
	press(m, " L", "done", "esc")
	if m.mode != ModeNormal || labels() != "map[kind:decision]" {
		t.Fatalf("esc labeled: %s", labels())
	}
}

func TestActionSheetLabels(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "bo", Text: "ready for review"})
	m := open(t, s, "ana", 40, 20)
	m.openMenu()
	for _, it := range m.actions.items {
		if it.label == "Label…" {
			drain(m, it.act())
		}
	}
	if m.mode != ModeLabel || m.labeling == 0 {
		t.Fatalf("Label in the action sheet: mode %v", m.mode)
	}
	assertFrame(t, m, 40, 20)
}

func TestCardsHideLabelsTheirHeadShows(t *testing.T) {
	m := open(t, tempStore(t), "ana", 80, 24)
	in := ledgerEvent("completed", "S02", "tests green")
	in.Labels["blocked"] = ""
	tags := ansi.Strip(strings.Join(m.labels(bus.Message{Labels: in.Labels}), " "))
	if tags != "▐S02▌ ▐blocked▌" {
		t.Fatalf("event card tags = %q", tags)
	}
	verdict := map[string]string{"kind": "verdict", "verdict": "pass", "step": "S02"}
	if tags := ansi.Strip(strings.Join(m.labels(bus.Message{Labels: verdict}), " ")); tags != "▐S02▌" {
		t.Fatalf("verdict card tags = %q", tags)
	}
	ask := map[string]string{"kind": "ask"}
	report := map[string]string{"kind": bus.KindReport, bus.LabelReport: "3", bus.LabelReport + ".1": "succeeded widgets/login 14"}
	if tags := ansi.Strip(strings.Join(m.labels(bus.Message{Labels: report}), " ")); tags != "▐kind=report▌" {
		t.Fatalf("report tags = %q", tags)
	}
	if tags := ansi.Strip(strings.Join(m.labels(bus.Message{Labels: ask}), " ")); tags != "▐kind=ask▌" {
		t.Fatalf("plain message tags = %q", tags)
	}
}

func TestSyncedStateLabelsStayCompact(t *testing.T) {
	m := open(t, tempStore(t), "ana", 80, 24)
	pr := map[string]string{"state": "open", "head": "abc1234def5678", "ci.build": "failure", "review": "changes_requested"}
	tags := m.labels(bus.Message{Labels: pr})
	if got := ansi.Strip(strings.Join(tags, " ")); got != "▐ci.build=failure▌ ▐head=abc1234▌ ▐review=changes_requested▌ ▐state=open▌" {
		t.Fatalf("PR tags = %q", got)
	}
	if tags[0] == m.tag(m.pal.solid, m.pal.chipText, false, "ci.build=failure") || tags[0] != m.tag(m.pal.solid, m.pal.alert, false, "ci.build=failure") {
		t.Fatal("a failing check is not drawn as an alert")
	}
}

func TestCodysReceiptsHideTheirBookkeeping(t *testing.T) {
	m := open(t, tempStore(t), "ana", 80, 24)
	receipt := bus.DelegationReceipt(bus.Message{ID: 4}, []bus.Delegation{{Sender: "ana/commander", Recipient: "ana/captain-spinner", Delivery: 5}})
	for _, labels := range []map[string]string{receipt.Labels, {"kind": "commander-start", "start.source": "4", "start.outcome": "started"}} {
		if tags := m.labels(bus.Message{Labels: labels}); len(tags) != 0 {
			t.Fatalf("%v shows %q", labels, tags)
		}
	}
}
