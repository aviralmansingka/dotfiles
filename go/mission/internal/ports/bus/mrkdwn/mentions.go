package mrkdwn

import (
	"regexp"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

var (
	controlRe = regexp.MustCompile(`<([^<>]+)>`)
	mentionRe = regexp.MustCompile(`(^|[^A-Za-z0-9._/@-])@([A-Za-z0-9][A-Za-z0-9._-]*(?:/[A-Za-z0-9][A-Za-z0-9._-]*)?)`)
	unescaper = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
	escaper   = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

func UnmappedActor(user string) string { return "slack." + user }

type Names func(id string) string

func ToBus(text string, users map[string]string, names Names) string {
	var b strings.Builder
	for _, s := range segments(text) {
		if s.code {
			b.WriteString(unescaper.Replace(fenceToBus(s.text)))
			continue
		}
		t := mrkdwnToMarkdown(s.text)
		t = controlRe.ReplaceAllStringFunc(t, func(token string) string {
			return controlToBus(token[1:len(token)-1], users, names)
		})
		b.WriteString(bus.ReplaceShortcodes(unescaper.Replace(t)))
	}
	return b.String()
}

func controlToBus(body string, users map[string]string, names Names) string {
	target, label, labeled := strings.Cut(body, "|")
	switch {
	case strings.HasPrefix(target, "@"):
		if actor, ok := users[target[1:]]; ok {
			return "@" + actor
		}
		if names != nil {
			if name := strings.ReplaceAll(names(target[1:]), "*", ""); name != "" {
				return "@**" + name + "**"
			}
		}
		return "@" + UnmappedActor(target[1:])
	case strings.HasPrefix(target, "#"):
		if labeled && label != "" {
			return "#" + label
		}
		if names != nil {
			if name := names(target[1:]); name != "" {
				return "#" + name
			}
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

func Alias(text, name, actor string) string {
	var b strings.Builder
	for _, s := range segments(text) {
		if s.code {
			b.WriteString(s.text)
			continue
		}
		b.WriteString(mentionRe.ReplaceAllStringFunc(s.text, func(match string) string {
			m := mentionRe.FindStringSubmatch(match)
			token := strings.TrimRight(m[2], ".-_")
			if !strings.EqualFold(token, name) {
				return match
			}
			return m[1] + "@" + actor + m[2][len(token):]
		}))
	}
	return b.String()
}

func ToSlack(author, text string, actors map[string]string) string {
	user, _, _ := strings.Cut(author, "/")
	var b strings.Builder
	for _, s := range segments(text) {
		escaped := escaper.Replace(s.text)
		if s.code {
			escaped = fenceToSlack(escaped)
		} else {
			escaped = markdownToMrkdwn(escaped)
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
	if id, ok := strings.CutPrefix(token, "slack."); ok && strings.IndexAny(id, "UW") == 0 && !strings.Contains(id, "/") {
		return id, true
	}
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
