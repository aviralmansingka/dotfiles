package github

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/tracker"
)

func TestGitHubRefusesWrongRepository(t *testing.T) {
	s := serveIssues(t)
	r := tracker.Record{Handle: "demo/build", Title: "Build", State: "ready"}
	s.sync(t, &r, tracker.Event{Kind: "define"})
	r.Ticket.URL = "https://github.com/another/repo/issues/17"
	r.State = "canceled"
	if _, err := s.client.Sync(r, tracker.Event{Kind: "canceled"}); err == nil || s.patches != 0 || len(s.comments) != 1 {
		t.Fatalf("accepted an issue number from a different repo: %v, %+v", err, s)
	}
}

func TestGitHubMissingDelimiter(t *testing.T) {
	for _, marker := range []string{"<!-- mission:begin -->", "<!-- mission:end -->"} {
		t.Run(marker, func(t *testing.T) {
			s := serveIssues(t)
			r := tracker.Record{Handle: "demo/edit", Title: "Edit", Goal: "Old goal", SpecHash: "abc", State: "ready"}
			s.sync(t, &r, tracker.Event{Kind: "define"})
			const before, after = "## Why\n\nMy notes\r\n", "\nMy footer  "
			s.body = before + strings.Replace(s.body, marker, "", 1) + after
			r.Goal, r.SpecHash = "New goal", "def"
			s.sync(t, &r, tracker.Event{Kind: "update"})
			if !strings.HasPrefix(s.body, before) || !strings.HasSuffix(s.body, after) || strings.Contains(s.body, "Old goal") || strings.Count(s.body, "New goal") != 1 || len(s.comments) != 2 || !strings.Contains(s.comments[1], "Restored") {
				t.Fatalf("partial repair: %+v", s)
			}
		})
	}
}
