package bustest

import (
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestFakePostsLikeTheStore(t *testing.T) {
	factory := func(t *testing.T) (bus.Store, func(*testing.T) bus.Store) {
		f := NewFake()
		return f, func(*testing.T) bus.Store { return f }
	}
	for name, fn := range map[string]func(*testing.T, Factory){
		"Threads": threads, "LabelsAndReservedConvention": labels, "Idempotency": idempotency, "Attachments": attachments, "MentionResolution": mentionResolution, "SubtreeAndText": subtreeAndText,
		"EditByAuthorOnly": editByAuthorOnly, "EditRevisionConflict": editRevisionConflict, "DeleteTombstones": deleteTombstones,
		"Schedules": schedules, "SlackLinks": slackLinks, "TypingIsEphemeral": typingIsEphemeral,
	} {
		t.Run(name, func(t *testing.T) { fn(t, factory) })
	}
}
