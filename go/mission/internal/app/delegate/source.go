package delegate

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const (
	ThroughLabel = "mission.through"
	SourceLabel  = "mission.source"
)

var wholeQuote = regexp.MustCompile(`(?s)^("[^"]*"|“[^”]*”|'[^']*')[.!]?$`)

func message(ctx context.Context, store bus.Store, id int64) (bus.Message, error) {
	got, err := store.Read(ctx, bus.ReadFilter{After: id - 1, Before: id + 1, Limit: 1})
	if err != nil {
		return bus.Message{}, err
	}
	if len(got) != 1 || got[0].ID != id {
		return bus.Message{}, mission.Problem("not_found", "message #%d does not exist", id)
	}
	return got[0], nil
}

func ownWord(ctx context.Context, store bus.Store, id int64, sender string) (bus.Message, error) {
	m, err := message(ctx, store, id)
	if err != nil {
		return m, err
	}
	if m.DeletedAt != nil {
		return m, mission.Problem("forbidden", "message #%d is deleted", id)
	}
	if bus.IsAgent(m.Author) || m.Labels[ThroughLabel] != "" {
		return m, mission.Problem("forbidden", "message #%d was not written by a person", id)
	}
	if m.Channel != bus.CommanderChannel {
		return m, mission.Problem("forbidden", "message #%d is in %s, not in the %s chat", id, m.Channel, bus.CommanderChannel)
	}
	if commander := bus.CommanderOf(m.Author); sender != commander {
		return m, mission.Problem("forbidden", "only %s may act on message #%d", commander, id)
	}
	if m.Re != 0 {
		root, err := message(ctx, store, m.Re)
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
	var own []string
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			continue
		}
		if !fenced && !strings.HasPrefix(line, ">") {
			own = append(own, line)
		}
	}
	said := strings.TrimSpace(strings.Join(own, "\n"))
	if wholeQuote.MatchString(said) {
		return ""
	}
	if strings.IndexFunc(said, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsSymbol(r) }) < 0 {
		return ""
	}
	return said
}
