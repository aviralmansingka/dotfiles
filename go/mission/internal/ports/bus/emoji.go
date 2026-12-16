package bus

import (
	"fmt"
	"regexp"
	"strings"
)

var emojiRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_+-]*$`)

var emojiNames = map[string]string{
	"👍":  "thumbs_up",
	"❤️": "heart",
	"❤":  "heart",
	"👀":  "eyes",
	"✅":  "white_check_mark",
	"🎉":  "tada",
	"😄":  "smile",
	"+1": "thumbs_up",
}

var emojiGlyphs = map[string]string{
	"thumbs_up":        "👍",
	"heart":            "❤️",
	"eyes":             "👀",
	"white_check_mark": "✅",
	"tada":             "🎉",
	"smile":            "😄",
}

func NormalizeEmoji(s string) (string, error) {
	s = strings.TrimSpace(s)
	if name, ok := emojiNames[s]; ok {
		return name, nil
	}
	name := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(s, ":"), ":"))
	if alias, ok := emojiNames[name]; ok {
		return alias, nil
	}
	if !emojiRe.MatchString(name) {
		return "", fmt.Errorf("%w: emoji %q", ErrInvalid, s)
	}
	return name, nil
}

func EmojiGlyph(name string) string {
	if g, ok := emojiGlyphs[name]; ok {
		return g
	}
	return ":" + name + ":"
}
