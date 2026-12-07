package bus

import (
	"errors"
	"fmt"
	"testing"
)

func TestResolveMentions(t *testing.T) {
	actors := []Actor{{ID: "ana/bo"}, {ID: "cy/pi"}}
	cases := map[string]string{
		"ping @bo.":                                   "[ana/bo]",
		"@cy/pi and @bo, @ana/bo again":               "[cy/pi ana/bo]",
		"mail me at x@example.com":                    "[]",
		"`@skip` and ``inside ` @skip\nmore`` @bo":    "[ana/bo]",
		"@bo\n```go\n@skip\n```\n@cy/pi":              "[ana/bo cy/pi]",
		"   ~~~~ examples\n~~~\n@skip\n~~~~~\n@cy/pi": "[cy/pi]",
		"@bo\n```\n@skip":                             "[ana/bo]",
		"literal ` before @cy/pi":                     "[cy/pi]",
		"thanks @bo- and @cy/pi_, done @bo...":        "[ana/bo cy/pi]",
	}
	for in, want := range cases {
		got, err := ResolveMentions("ana/captain", in, actors)
		if err != nil || fmt.Sprint(got) != want {
			t.Errorf("ResolveMentions(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	if _, err := ResolveMentions("ana", "@cy/pi/other", actors); !errors.Is(err, ErrUnknownMention) {
		t.Fatalf("overqualified mention: %v", err)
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
