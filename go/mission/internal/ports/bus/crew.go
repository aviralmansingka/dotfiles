package bus

import (
	"slices"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

var crewRoles = []string{"trooper", "scout", "judge"}

func MissionSlug(channel string) (string, bool) {
	handle, ok := strings.CutPrefix(channel, "m/")
	if !ok {
		return "", false
	}
	_, slug, err := mission.SplitHandle(handle)
	return slug, err == nil
}

func CrewShort(channel, actor string) (string, bool) {
	slug, ok := MissionSlug(channel)
	if !ok {
		return "", false
	}
	profile := actor
	if _, p, agent := strings.Cut(actor, "/"); agent {
		profile = p
	}
	if profile == "captain-"+slug {
		return "captain", true
	}
	for _, role := range crewRoles {
		if n, ok := strings.CutPrefix(profile, role+"-"+slug+"-"); ok && number(n) {
			return role + "-" + n, true
		}
	}
	return "", false
}

func CrewProfile(channel, short string) (string, bool) {
	slug, ok := MissionSlug(channel)
	if !ok {
		return "", false
	}
	if short == "captain" {
		return "captain-" + slug, true
	}
	role, n, _ := strings.Cut(short, "-")
	for _, r := range crewRoles {
		if role == r && number(n) {
			return role + "-" + slug + "-" + n, true
		}
	}
	return "", false
}

func CrewName(channel, actor string) string {
	if short, ok := CrewShort(channel, actor); ok {
		return short
	}
	if _, profile, ok := strings.Cut(actor, "/"); ok {
		return profile
	}
	return actor
}

func ShortenCrewMentions(channel, author, text string, mentions []string) string {
	if _, ok := MissionSlug(channel); !ok || len(mentions) == 0 {
		return text
	}
	user, _, _ := strings.Cut(author, "/")
	return mentionRe.ReplaceAllStringFunc(text, func(match string) string {
		at := strings.IndexByte(match, '@')
		token := match[at+1:]
		trimmed := strings.TrimRight(token, ".-_")
		id := trimmed
		if !strings.Contains(id, "/") {
			id = user + "/" + id
			if !slices.Contains(mentions, id) && slices.Contains(mentions, trimmed) {
				id = trimmed
			}
		}
		short, ok := CrewShort(channel, id)
		if !ok || !slices.Contains(mentions, id) {
			return match
		}
		return match[:at+1] + short + token[len(trimmed):]
	})
}

func number(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
