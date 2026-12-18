package bustest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func hitIDs(t *testing.T, s bus.Store, q bus.SearchQuery) []int64 {
	t.Helper()
	var out []int64
	for _, h := range ok(s.Search(context.Background(), q)).get(t) {
		out = append(out, h.Message.ID)
	}
	return out
}

func search(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	deploy := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "Deploying the café build tonight"})
	reply := post(t, s, bus.PostInput{Re: deploy.ID, Author: "bo/pi", Text: "The deploy log is at https://ci.example/run/7"})
	other := post(t, s, bus.PostInput{Channel: "ops/web", Author: "bo/pi", Text: "deploy preview", Attachments: []bus.AttachmentInput{{Name: "shot.png", Data: []byte("png")}}})
	post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "lunch?"})
	gone := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "deploy secret"})
	ok(s.Delete(ctx, "ana", gone.ID)).get(t)

	if got := hitIDs(t, s, bus.SearchQuery{Text: "deplo"}); !eq(got, []int64{other.ID, reply.ID, deploy.ID}) {
		t.Fatalf("prefix search = %v", got)
	}
	hits := ok(s.Search(ctx, bus.SearchQuery{Text: "cafe tonight"})).get(t)
	if len(hits) != 1 || hits[0].Message.ID != deploy.ID || !strings.Contains(hits[0].Snippet, bus.MatchOpen+"café"+bus.MatchClose) ||
		hits[0].Message.Text != deploy.Text {
		t.Fatalf("diacritics and AND = %+v", hits)
	}
	for _, tc := range []struct {
		q    bus.SearchQuery
		want []int64
	}{
		{bus.SearchQuery{Text: "deploy", Channel: "ops"}, []int64{other.ID, reply.ID, deploy.ID}},
		{bus.SearchQuery{Text: "deploy", Channel: "ops/web"}, []int64{other.ID}},
		{bus.SearchQuery{Text: "deploy", From: "pi"}, []int64{other.ID, reply.ID}},
		{bus.SearchQuery{Text: "deploy", From: "ana"}, []int64{deploy.ID}},
		{bus.SearchQuery{Has: []string{bus.HasLink}}, []int64{reply.ID}},
		{bus.SearchQuery{Text: "deploy", Has: []string{bus.HasFile}}, []int64{other.ID}},
		{bus.SearchQuery{Text: "deploy", Limit: 1}, []int64{other.ID}},
		{bus.SearchQuery{Text: "deploy", Before: time.Now().Add(-time.Hour)}, nil},
		{bus.SearchQuery{Text: "deploy", After: time.Now().Add(-time.Hour), From: "ana"}, []int64{deploy.ID}},
		{bus.SearchQuery{Text: "secret"}, nil},
		{bus.SearchQuery{Text: `"(`}, nil},
	} {
		if tc.q.Text == `"(` {
			if _, err := s.Search(ctx, tc.q); !errors.Is(err, bus.ErrInvalid) {
				t.Errorf("punctuation only: %v", err)
			}
			continue
		}
		if got := hitIDs(t, s, tc.q); !eq(got, tc.want) {
			t.Errorf("Search(%+v) = %v, want %v", tc.q, got, tc.want)
		}
	}

	ok(s.Edit(ctx, "ana", deploy.ID, "Rolled back the build", bus.AnyRevision)).get(t)
	if got := hitIDs(t, s, bus.SearchQuery{Text: "cafe"}); len(got) != 0 {
		t.Fatalf("an edit left the old text searchable: %v", got)
	}
	if got := hitIDs(t, s, bus.SearchQuery{Text: "rolled"}); !eq(got, []int64{deploy.ID}) {
		t.Fatalf("an edit's new text is not searchable: %v", got)
	}
	for _, q := range []bus.SearchQuery{{}, {Text: "x", Has: []string{"pdf"}}, {Text: "x", Channel: "bad channel"}} {
		if _, err := s.Search(ctx, q); !errors.Is(err, bus.ErrInvalid) {
			t.Errorf("Search(%+v) err = %v", q, err)
		}
	}
}
