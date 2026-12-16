package slack

import (
	"regexp"
	"strings"
)

var (
	controlRe = regexp.MustCompile(`<([^<>]+)>`)
	mentionRe = regexp.MustCompile(`(^|[^A-Za-z0-9._/@-])@([A-Za-z0-9][A-Za-z0-9._-]*(?:/[A-Za-z0-9][A-Za-z0-9._-]*)?)`)
	unescaper = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
	escaper   = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

func UnmappedActor(user string) string { return "slack." + user }

func ToBus(text string, users map[string]string) string {
	var b strings.Builder
	for _, s := range segments(text) {
		if !s.code {
			s.text = controlRe.ReplaceAllStringFunc(s.text, func(token string) string {
				return controlToBus(token[1:len(token)-1], users)
			})
		}
		b.WriteString(unescaper.Replace(s.text))
	}
	return b.String()
}

func controlToBus(body string, users map[string]string) string {
	target, label, labeled := strings.Cut(body, "|")
	switch {
	case strings.HasPrefix(target, "@"):
		if actor, ok := users[target[1:]]; ok {
			return "@" + actor
		}
		return "@" + UnmappedActor(target[1:])
	case strings.HasPrefix(target, "#"):
		if labeled {
			return "#" + label
		}
		return target
	case strings.HasPrefix(target, "!"):
		if labeled {
			return label
		}
		return "@" + strings.TrimPrefix(target, "!")
	case !labeled || label == target || "mailto:"+label == target:
		return strings.TrimPrefix(target, "mailto:")
	}
	return "[" + label + "](" + target + ")"
}

func ToSlack(author, text string, actors map[string]string) string {
	user, _, _ := strings.Cut(author, "/")
	var b strings.Builder
	for _, s := range segments(text) {
		escaped := escaper.Replace(s.text)
		if !s.code {
			escaped = mentionRe.ReplaceAllStringFunc(escaped, func(match string) string {
				m := mentionRe.FindStringSubmatch(match)
				token := strings.TrimRight(m[2], ".-_")
				if id, ok := slackUser(user, token, actors); ok {
					return m[1] + "<@" + id + ">" + m[2][len(token):]
				}
				return match
			})
		}
		b.WriteString(escaped)
	}
	return b.String()
}

func slackUser(user, token string, actors map[string]string) (string, bool) {
	if !strings.Contains(token, "/") {
		if id, ok := actors[user+"/"+token]; ok {
			return id, true
		}
	}
	id, ok := actors[token]
	return id, ok
}

type segment struct {
	text string
	code bool
}

func segments(text string) []segment {
	var out []segment
	start := 0
	for i := 0; i < len(text); {
		if text[i] != '`' {
			i++
			continue
		}
		fence := "`"
		if strings.HasPrefix(text[i:], "```") {
			fence = "```"
		}
		end := strings.Index(text[i+len(fence):], fence)
		if end < 0 {
			i += len(fence)
			continue
		}
		end += i + 2*len(fence)
		out = append(out, segment{text[start:i], false}, segment{text[i:end], true})
		start, i = end, end
	}
	return append(out, segment{text[start:], false})
}
