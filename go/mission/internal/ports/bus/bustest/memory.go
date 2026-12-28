package bustest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func RunMemory(t *testing.T, s bus.Store, m bus.Memory) {
	ctx := context.Background()
	const cody = "ana/commander"
	for _, a := range []string{cody, "ana/captain-docs", "bo/commander"} {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	say := func(author, channel, text string, mentions ...string) int64 {
		t.Helper()
		return post(t, s, bus.PostInput{Channel: channel, Author: author, Text: text, Mentions: mentions}).ID
	}
	texts := func(f bus.NoteFilter) string {
		t.Helper()
		var out []string
		for _, n := range ok(m.Notes(ctx, f)).get(t) {
			out = append(out, n.Project+":"+n.Text)
		}
		return strings.Join(out, "|")
	}
	ask := say("ana", bus.CommanderChannel, "From now on, record every PR.")

	t.Run("KeepsWhatThePersonSaid", func(t *testing.T) {
		in := bus.NoteInput{Actor: cody, Project: "Battlefront", Kind: bus.NoteRule, Text: " Record\nevery  PR. ", Source: ask}
		n := ok(m.Remember(ctx, in)).get(t)
		if n.ID == 0 || n.Owner != "ana" || n.Project != "Battlefront" || n.Kind != bus.NoteRule || n.Text != "Record every PR." || n.Source != ask || n.Author != cody || n.CreatedAt.IsZero() || n.EndedAt != nil {
			t.Fatalf("note = %+v", n)
		}
		if again := ok(m.Remember(ctx, in)).get(t); again.ID != n.ID {
			t.Fatalf("a resent note was kept twice: %+v", again)
		}
		general := ok(m.Remember(ctx, bus.NoteInput{Actor: "ana", Kind: bus.NoteDecision, Text: "The bus stays on the homelab."})).get(t)
		if !general.Everywhere() || general.Author != "ana" || general.Source != 0 {
			t.Fatalf("general note = %+v", general)
		}
		if got := texts(bus.NoteFilter{Owner: "ana"}); got != "Battlefront:Record every PR.|:The bus stays on the homelab." {
			t.Fatalf("notes = %q", got)
		}
		if got := texts(bus.NoteFilter{Owner: "bo"}); got != "" {
			t.Fatalf("bo reads ana's notes: %q", got)
		}
	})

	t.Run("AMentionElsewhereCounts", func(t *testing.T) {
		id := say("ana", "m/dotfiles/docs", "@commander always squash.", cody)
		n := ok(m.Remember(ctx, bus.NoteInput{Actor: cody, Project: "ops", Kind: bus.NoteRule, Text: "Always squash.", Source: id})).get(t)
		ok(m.Forget(ctx, bus.ForgetInput{Actor: cody, Project: "ops", ID: n.ID, Source: id})).get(t)
	})

	t.Run("ReplaceAndRemoveKeepHistory", func(t *testing.T) {
		old := ok(m.Remember(ctx, bus.NoteInput{Actor: "ana", Project: "ops", Kind: bus.NoteRule, Text: "Deploy on Fridays."})).get(t)
		change := say("ana", bus.CommanderChannel, "Never deploy on Fridays.")
		in := bus.NoteInput{Actor: cody, Project: "OPS", Kind: bus.NoteRule, Text: "Never deploy on Fridays.", Source: change, Replaces: old.ID}
		wide := in
		wide.Project = ""
		if _, err := m.Remember(ctx, wide); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("a note for one project was replaced everywhere: %v", err)
		}
		elsewhere := in
		elsewhere.Project = "web"
		if _, err := m.Remember(ctx, elsewhere); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("another project's note was replaced: %v", err)
		}
		next := ok(m.Remember(ctx, in)).get(t)
		if next.Replaces != old.ID {
			t.Fatalf("replacement = %+v", next)
		}
		if again := ok(m.Remember(ctx, in)).get(t); again.ID != next.ID {
			t.Fatalf("a resent replacement was kept twice: %+v", again)
		}
		if got := texts(bus.NoteFilter{Owner: "ana"}); strings.Contains(got, "ops:") || !strings.Contains(got, "OPS:Never deploy on Fridays.") {
			t.Fatalf("notes = %q", got)
		}
		if _, err := m.Forget(ctx, bus.ForgetInput{Actor: cody, Project: "web", ID: next.ID, Source: change}); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("another project's note was removed: %v", err)
		}
		if _, err := m.Forget(ctx, bus.ForgetInput{Actor: "bo", ID: next.ID}); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("bo removed ana's note: %v", err)
		}
		forget := say("ana", bus.CommanderChannel, "Forget that.")
		gone := ok(m.Forget(ctx, bus.ForgetInput{Actor: cody, Project: "ops", ID: next.ID, Source: forget})).get(t)
		if gone.EndedAt == nil || gone.EndedBy != cody || gone.EndedSource != forget {
			t.Fatalf("removed note = %+v", gone)
		}
		if _, err := m.Forget(ctx, bus.ForgetInput{Actor: "ana", ID: next.ID}); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("a removed note was removed again: %v", err)
		}
		if _, err := m.Remember(ctx, bus.NoteInput{Actor: "ana", Project: "ops", Kind: bus.NoteRule, Text: "Deploy at noon.", Replaces: next.ID}); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("a removed note was replaced: %v", err)
		}
		if got := texts(bus.NoteFilter{Owner: "ana"}); strings.Contains(strings.ToLower(got), "ops:") {
			t.Fatalf("notes = %q", got)
		}
		var history []bus.Note
		for _, n := range ok(m.Notes(ctx, bus.NoteFilter{Owner: "ana", Ended: true})).get(t) {
			if n.ID == old.ID || n.ID == next.ID {
				history = append(history, n)
			}
		}
		if len(history) != 2 || history[0].EndedAt == nil || history[0].EndedSource != change || history[0].Text != "Deploy on Fridays." || history[1].EndedAt == nil {
			t.Fatalf("history = %+v", history)
		}
	})

	t.Run("Refuses", func(t *testing.T) {
		before := texts(bus.NoteFilter{Owner: "ana", Ended: true})
		reply := post(t, s, bus.PostInput{Re: ask, Author: "ana", Text: "Always lint."}).ID
		deleted := say("ana", bus.CommanderChannel, "Always wait.")
		ok(s.Delete(ctx, "ana", deleted)).get(t)
		rule := func(actor string, source int64, text string) bus.NoteInput {
			return bus.NoteInput{Actor: actor, Project: "ops", Kind: bus.NoteRule, Text: text, Source: source}
		}
		for name, c := range map[string]struct {
			in   bus.NoteInput
			want error
		}{
			"no source":         {rule(cody, 0, "Always lint."), bus.ErrForbidden},
			"agent's message":   {rule(cody, say("ana/captain-docs", bus.CommanderChannel, "Always lint."), "Always lint."), bus.ErrForbidden},
			"own message":       {rule(cody, say(cody, bus.CommanderChannel, "Always lint."), "Always lint."), bus.ErrForbidden},
			"another person":    {rule(cody, say("bo", bus.CommanderChannel, "Always lint."), "Always lint."), bus.ErrForbidden},
			"bo's commander":    {rule("bo/commander", ask, "Always lint."), bus.ErrForbidden},
			"not to him":        {rule(cody, say("ana", "general", "Always lint."), "Always lint."), bus.ErrForbidden},
			"untagged reply":    {rule(cody, reply, "Always lint."), bus.ErrForbidden},
			"deleted message":   {rule(cody, deleted, "Always wait."), bus.ErrForbidden},
			"missing message":   {rule(cody, 1<<40, "Always lint."), bus.ErrNotFound},
			"captain":           {rule("ana/captain-docs", ask, "Always lint."), bus.ErrForbidden},
			"trooper":           {rule("ana/trooper-docs-1", ask, "Always lint."), bus.ErrForbidden},
			"empty":             {rule("ana", 0, " \n"), bus.ErrInvalid},
			"too long":          {rule("ana", 0, strings.Repeat("é", bus.MaxNote+1)), bus.ErrInvalid},
			"token":             {rule("ana", 0, "Use ghp_"+strings.Repeat("a1B2", 9)+" for GitHub."), bus.ErrInvalid},
			"password":          {rule("ana", 0, "The password is hunter22."), bus.ErrInvalid},
			"password in a URL": {rule("ana", 0, "Use postgres://ana:pw@db.example/bus."), bus.ErrInvalid},
			"private key":       {rule("ana", 0, "-----BEGIN OPENSSH PRIVATE KEY----- b3BlbnNz"), bus.ErrInvalid},
			"long random run":   {rule("ana", 0, "Sign in with "+strings.Repeat("aZ3x", 10)), bus.ErrInvalid},
			"unknown kind":      {bus.NoteInput{Actor: "ana", Kind: "hint", Text: "Always lint."}, bus.ErrInvalid},
		} {
			if n, err := m.Remember(ctx, c.in); !errors.Is(err, c.want) {
				t.Errorf("%s: %+v, %v", name, n, err)
			}
		}
		if after := texts(bus.NoteFilter{Owner: "ana", Ended: true}); after != before {
			t.Fatalf("a refused note was kept: %q", after)
		}
		kept := ok(m.Notes(ctx, bus.NoteFilter{Owner: "ana"})).get(t)[0]
		for name, in := range map[string]bus.ForgetInput{
			"no source": {Actor: cody, ID: kept.ID},
			"captain":   {Actor: "ana/captain-docs", ID: kept.ID, Source: ask},
		} {
			if _, err := m.Forget(ctx, in); !errors.Is(err, bus.ErrForbidden) {
				t.Errorf("remove, %s: %v", name, err)
			}
		}
		long := ok(m.Remember(ctx, rule("ana", 0, strings.Repeat("é", bus.MaxNote)))).get(t)
		if len([]rune(long.Text)) != bus.MaxNote {
			t.Fatalf("the longest note was cut: %d", len([]rune(long.Text)))
		}
	})

	t.Run("OrdinaryWordsAreNotSecrets", func(t *testing.T) {
		for _, text := range []string{
			"Never print a token in a log.", "The token limit is 6000 characters.", "Keep every password in OpenBao.",
			"Pin commits like 945332f0c1d2e3f4a5b6c7d8e9f0a1b2c3d4e5f6.", "Run TestEverythingMovesWithItsIdsAndFiles before a merge.",
			"Read https://github.com/ana/dotfiles/blob/main/go/mission/README.md first.", "Set npm_config_registry in CI.", "Use task-runner-one for sk-learn-based jobs.",
		} {
			ok(m.Remember(ctx, bus.NoteInput{Actor: "ana", Kind: bus.NoteRule, Text: text})).get(t)
		}
	})
}
