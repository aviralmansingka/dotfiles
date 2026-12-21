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
		got, err := ResolveMentions("", "ana/captain", in, actors)
		if err != nil || fmt.Sprint(got) != want {
			t.Errorf("ResolveMentions(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	if _, err := ResolveMentions("", "ana", "@cy/pi/other", actors); !errors.Is(err, ErrUnknownMention) {
		t.Fatalf("overqualified mention: %v", err)
	}
	if _, err := ResolveMentions("", "ana/captain", "@dee", actors); !errors.Is(err, ErrUnknownMention) ||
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

func TestParseRepeat(t *testing.T) {
	saturday := time.Date(2026, 1, 3, 10, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		in, rest, repeat string
		every            time.Duration
		weekdays         bool
		at               time.Time
	}{
		{"weekday 9:00 standup", "standup", "every weekday 09:00", 24 * time.Hour, true, time.Date(2026, 1, 5, 9, 0, 0, 0, time.Local)},
		{"2h ping", "ping", "every 2h", 2 * time.Hour, false, saturday.Add(2 * time.Hour)},
		{"day 17:00 wrap up", "wrap up", "every day 17:00", 24 * time.Hour, false, time.Date(2026, 1, 3, 17, 0, 0, 0, time.Local)},
		{"week 9:00 review", "review", "every Sun 09:00", 7 * 24 * time.Hour, false, time.Date(2026, 1, 4, 9, 0, 0, 0, time.Local)},
		{"90m 9:00 x", "9:00 x", "every 1h30m", 90 * time.Minute, false, saturday.Add(90 * time.Minute)},
		{"3d hi", "hi", "every 3d 10:00", 72 * time.Hour, false, saturday.Add(72 * time.Hour)},
	} {
		every, weekdays, at, rest, err := ParseRepeat(tc.in, saturday)
		if err != nil || every != tc.every || weekdays != tc.weekdays || !at.Equal(tc.at) || rest != tc.rest {
			t.Errorf("ParseRepeat(%q) = %v %v %v %q %v", tc.in, every, weekdays, at, rest, err)
			continue
		}
		s := Schedule{EverySecs: int64(every / time.Second), Weekdays: weekdays, NextAt: &at}
		if got := s.Repeat(); got != tc.repeat {
			t.Errorf("Repeat(%q) = %q, want %q", tc.in, got, tc.repeat)
		}
	}
	for _, in := range []string{"fortnight x", "0s x", "1500ms x", "-2h x", ""} {
		if _, _, _, _, err := ParseRepeat(in, saturday); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseRepeat(%q) err = %v", in, err)
		}
	}
	ends := Schedule{EverySecs: 3600, TimesLeft: 3}
	if got := ends.Repeat(); got != "every 1h, 3 left" {
		t.Errorf("Repeat with times = %q", got)
	}
	if got := (Schedule{EverySecs: 30}).Repeat(); got != "every 30s" {
		t.Errorf("Repeat 30s = %q", got)
	}
	if got := (Schedule{}).Repeat(); got != "" {
		t.Errorf("one-off Repeat = %q", got)
	}
}

func TestParseSearch(t *testing.T) {
	now := time.Date(2026, 1, 7, 15, 0, 0, 0, time.Local)
	q, err := ParseSearch("deploy in:#ops/web from:@pi has:file has:link before:2026-01-06 after:3d canary", now)
	if err != nil || q.Text != "deploy canary" || q.Channel != "ops/web" || q.From != "pi" || len(q.Has) != 2 ||
		!q.Before.Equal(time.Date(2026, 1, 6, 0, 0, 0, 0, time.Local)) || !q.After.Equal(now.Add(-72*time.Hour)) {
		t.Fatalf("ParseSearch = %+v, %v", q, err)
	}
	if q, err := ParseSearch("after:yesterday in:ops", now); err != nil || q.Text != "" || !q.After.Equal(time.Date(2026, 1, 6, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("filters only = %+v, %v", q, err)
	}
	if q, _ := ParseSearch("ratio 3:2 ok", now); q.Text != "ratio 3:2 ok" {
		t.Fatalf("a colon in a word = %q", q.Text)
	}
	for _, in := range []string{"", "  ", "has:pdf x", "before:soon x", "in:bad//c x", `"()"`, "from:a/b/c x"} {
		if _, err := ParseSearch(in, now); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseSearch(%q) err = %v", in, err)
		}
	}
}
