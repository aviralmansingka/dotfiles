package steer

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"mission.local/prototype/internal/app/delegate"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const (
	ThroughLabel = "mission.through"
	SourceLabel  = "mission.source"
)

var wholeQuote = regexp.MustCompile(`(?s)^("[^"]*"|“[^”]*”|'[^']*')[.!]?$`)

func ownWord(ctx context.Context, store bus.Store, id int64, sender string) (bus.Message, error) {
	m, err := delegate.ReadMessage(ctx, store, id)
	if err != nil {
		return m, err
	}
	if m.DeletedAt != nil {
		return m, mission.Problem("forbidden", "message #%d is deleted", id)
	}
	if bus.IsAgent(m.Author) || m.Labels[ThroughLabel] != "" {
		return m, mission.Problem("forbidden", "message #%d was not written by a person", id)
	}
	if !bus.IsCommanderChat(m.Channel) {
		return m, mission.Problem("forbidden", "message #%d is in %s, not in a commander's chat", id, m.Channel)
	}
	if commander := bus.CommanderOf(m.Author); sender != commander {
		return m, mission.Problem("forbidden", "only %s may act on message #%d", commander, id)
	}
	if m.Re != 0 {
		root, err := delegate.ReadMessage(ctx, store, m.Re)
		if err != nil {
			return m, err
		}
		if !bus.UnderCommander(m, root) {
			return m, mission.Problem("forbidden", "message #%d replies in a thread that %s did not open", id, sender)
		}
	}
	if spoken(m.Text) == "" {
		return m, mission.Problem("forbidden", "message #%d holds only quoted text", id)
	}
	return m, nil
}

func spoken(text string) string {
	said := strings.TrimSpace(delegate.OwnWords(text))
	if wholeQuote.MatchString(said) {
		return ""
	}
	if strings.IndexFunc(said, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsSymbol(r) }) < 0 {
		return ""
	}
	return said
}
