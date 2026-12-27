package holotable

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const longRefusal = `github: PATCH /issues/1137: 422 Unprocessable Entity: Validation Failed: Label name invalid: "model:example-vendor-very-long-model-name-number-01-extra"`

func TestATrackerRefusalShowsItsReasonOnDesktopAndPhone(t *testing.T) {
	src := NewDemoMissions(time.Now())
	src.cards[0].Target, src.cards[0].Waiting, src.cards[0].SyncError = "GitHub ana/repo", 1, longRefusal

	wide := missionsModel(t, 160, 45, src)
	want := strings.Join(strings.Fields(longRefusal), " ")
	wideRows := wide.behindLines([]MissionCard{src.cards[0]}, 160-3)
	if len(wideRows) != 2 {
		t.Fatalf("the desktop banner has %d lines, want a title and the reason:\n%s", len(wideRows), strings.Join(wideRows, "\n"))
	}
	if got := strings.Join(strings.Fields(ansi.Strip(strings.Join(wideRows, " "))), " "); !strings.Contains(got, want) {
		t.Fatalf("the desktop banner cut the reason: %q", got)
	}
	assertFrame(t, wide, 160, 45)

	phone := missionsModel(t, 48, 40, src)
	rows := phone.behindLines([]MissionCard{src.cards[0]}, 48-3)
	if len(rows) != 4 {
		t.Fatalf("the phone banner has %d lines, want a title and 3 reason lines:\n%s", len(rows), strings.Join(rows, "\n"))
	}
	last := strings.TrimRight(ansi.Strip(rows[3]), " ")
	if !strings.HasSuffix(last, "…") {
		t.Fatalf("the third reason line has no ellipsis: %q", last)
	}
	screen := screenText(phone)
	joined := strings.Join(strings.Fields(screen), " ")
	for _, want := range []string{"Validation Failed", "Label name invalid", "…", "Tracker edits flow back to the bus"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("the phone screen lacks %q:\n%s", want, screen)
		}
	}
	if strings.Contains(joined, "number-01-extra") {
		t.Fatalf("the phone showed more than three reason lines:\n%s", screen)
	}
	assertFrame(t, phone, 48, 40)
}
