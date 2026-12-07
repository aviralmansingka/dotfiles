package bus

import (
	"errors"
	"fmt"
	"testing"
)

func TestParseMentions(t *testing.T) {
	cases := map[string]string{
		"ping @ana.":                    "[ana]",
		"@bo/pi and @ana, @bo/pi again": "[bo/pi ana]",
		"mail me at x@example.com":      "[]",
		"(@cy) @a/b/c":                  "[cy a/b]",
		"no mentions":                   "[]",
	}
	for in, want := range cases {
		if got := fmt.Sprint(ParseMentions(in)); got != want {
			t.Errorf("ParseMentions(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestMergeMentionsDropsAuthorAndDuplicates(t *testing.T) {
	got, err := MergeMentions("ana", []string{"bo", "ana"}, "hi @bo @cy @ana")
	if err != nil || fmt.Sprint(got) != "[bo cy]" {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := MergeMentions("ana", []string{"bad id"}, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad mention: %v", err)
	}
}

func TestValidators(t *testing.T) {
	for _, p := range []string{"general", "m/dotfiles/bus-store", "dm/ana/bo"} {
		if ValidChannel(p) != nil {
			t.Errorf("channel %q refused", p)
		}
	}
	for _, p := range []string{"", "/a", "a/", "a//b", "a b", "../x"} {
		if ValidChannel(p) == nil {
			t.Errorf("channel %q accepted", p)
		}
	}
	for _, a := range []string{"ana", "ana/pi"} {
		if ValidActor(a) != nil {
			t.Errorf("actor %q refused", a)
		}
	}
	for _, a := range []string{"", "a/b/c", "@ana", "a b"} {
		if ValidActor(a) == nil {
			t.Errorf("actor %q accepted", a)
		}
	}
	if !errors.Is(ValidLabels(map[string]string{"mission.step": "S01"}, false), ErrReservedLabel) {
		t.Error("reserved label accepted")
	}
	if ValidLabels(map[string]string{"mission.step": "S01"}, true) != nil {
		t.Error("reserved label refused when reserved")
	}
	if ValidLabels(map[string]string{"k": "a\nb"}, false) == nil {
		t.Error("newline value accepted")
	}
}
