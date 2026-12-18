package bus

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestResolveMentions(t *testing.T) {
	actors := []Actor{{ID: "ana/bo"}, {ID: "cy/pi"}, {ID: "cy"}, {ID: "bo"}}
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
		"@cy, the human, and @cy/pi":                  "[cy cy/pi]",
		"@bo prefers the profile over the user bo":    "[ana/bo]",
		"@cy twice: @cy":                              "[cy]",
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
	if _, err := ResolveMentions("ana/captain", "@dee", actors); !errors.Is(err, ErrUnknownMention) ||
		!strings.Contains(err.Error(), "@dee (ana/dee or dee;") {
		t.Fatalf("unknown bare mention: %v", err)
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

func TestNormalizeEmoji(t *testing.T) {
	for in, want := range map[string]string{"eyes": "eyes", ":eyes:": "eyes", "👀": "eyes", "👍": "thumbs_up", "❤️": "heart",
		"✅": "white_check_mark", "🎉": "tada", "😄": "smile", ":+1:": "thumbs_up", "Tada": "tada", "🚀": "rocket", "⚠️": "warning",
		"thumbsup": "thumbs_up", "-1": "thumbs_down", "+1::skin-tone-3": "thumbs_up", "partyparrot": "partyparrot"} {
		if got, err := NormalizeEmoji(in); err != nil || got != want {
			t.Errorf("NormalizeEmoji(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "::", "two words", "🦀", "_x"} {
		if _, err := NormalizeEmoji(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("NormalizeEmoji(%q) = %v, want ErrInvalid", in, err)
		}
	}
}

func TestReplaceShortcodes(t *testing.T) {
	for in, want := range map[string]string{
		"ship it :rocket::fire:":        "ship it 🚀🔥",
		":+1::skin-tone-2: done":        "👍 done",
		":partyparrot: stays":           ":partyparrot: stays",
		"time 10:30:00 and a:b:c":       "time 10:30:00 and a:b:c",
		":white_check_mark: :thumbsup:": "✅ 👍",
	} {
		if got := ReplaceShortcodes(in); got != want {
			t.Errorf("ReplaceShortcodes(%q) = %q, want %q", in, got, want)
		}
	}
	if EmojiGlyph("rocket") != "🚀" || EmojiGlyph("+1") != "👍" || EmojiGlyph("partyparrot") != ":partyparrot:" {
		t.Error("EmojiGlyph misses the table")
	}
}

func TestParseWhen(t *testing.T) {
	now := time.Date(2026, 12, 16, 14, 5, 0, 0, time.Local)
	for in, want := range map[string]time.Time{
		"30m":              now.Add(30 * time.Minute),
		"17:00":            time.Date(2026, 12, 16, 17, 0, 0, 0, time.Local),
		"9:00":             time.Date(2026, 12, 17, 9, 0, 0, 0, time.Local),
		"tomorrow 9:00":    time.Date(2026, 12, 17, 9, 0, 0, 0, time.Local),
		"2027-01-02T15:04": time.Date(2027, 1, 2, 15, 4, 0, 0, time.Local),
	} {
		if got, err := ParseWhen(in, now); err != nil || !got.Equal(want) {
			t.Errorf("ParseWhen(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "-5m", "soon", "25:00", "tomorrow"} {
		if _, err := ParseWhen(in, now); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseWhen(%q) err = %v", in, err)
		}
	}
}
