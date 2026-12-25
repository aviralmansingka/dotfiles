package proposals

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/define"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

const handle = "sandbox/edits"

type bench struct {
	*Proposals
	bus bus.Store
}

func newBench(t *testing.T) bench {
	t.Helper()
	t.Setenv("MISSION_USER", "ana")
	files, err := statefs.Open(t.TempDir())
	must(t, err)
	rt := missionstest.NewFake()
	store := &missionstore.Store{Files: files, Format: files, Edits: files, Runtime: rt, Queue: rt, Registry: rt}
	_, err = store.AddRepo("sandbox", t.TempDir(), "")
	must(t, err)
	b, err := sqlitebus.Open(context.Background(), filepath.Join(t.TempDir(), "bus.db"), blobstore.Dir(t.TempDir()))
	must(t, err)
	t.Cleanup(func() { b.Close() })
	l := &ledger.Ledger{Records: store, Repos: store, Files: store, Outbox: store, Writer: "test"}
	p := &Proposals{Definer: &define.Definer{Ledger: l, Records: store, Definitions: store, Files: store, Format: store},
		Bus: func() (bus.Store, error) { return b, nil }}
	_, err = l.Create(mission.Mission{Repo: "sandbox", Slug: "edits", Title: "Edits", Goal: "exercise edits", Kind: "research",
		Steps: []mission.Step{{Title: "Draft", Acceptance: "It exists."}, {Title: "Ship"}}})
	must(t, err)
	return bench{p, b}
}

func (b bench) brief(t *testing.T, old, new string) []byte {
	t.Helper()
	brief, err := b.Definer.Brief(handle)
	must(t, err)
	if !strings.Contains(string(brief), old) {
		t.Fatalf("the brief lacks %q:\n%s", old, brief)
	}
	return []byte(strings.Replace(string(brief), old, new, 1))
}

func (b bench) propose(t *testing.T, edit int, title, old, new string) Receipt {
	t.Helper()
	rec, err := b.Propose(context.Background(), handle, Draft{Brief: b.brief(t, old, new), Title: title, Note: "because", Edit: edit, Author: "ana/commander"})
	must(t, err)
	return rec
}

func (b bench) notes(t *testing.T) []Note {
	t.Helper()
	threads, err := b.Threads(context.Background())
	must(t, err)
	r, err := b.Definer.Ledger.Load(handle)
	must(t, err)
	return Aged(threads[handle], r)
}

func (b bench) acceptance(t *testing.T) string {
	t.Helper()
	r, err := b.Definer.Ledger.Load(handle)
	must(t, err)
	return r.Mission.Steps[0].Acceptance
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, err error, code string) {
	t.Helper()
	if d, ok := err.(*mission.DomainError); !ok || d.Code != code {
		t.Fatalf("got %v, want %s", err, code)
	}
}

func statuses(notes []Note) []State {
	var out []State
	for _, n := range notes {
		if n.Edit != nil {
			out = append(out, n.Edit.State)
		}
	}
	return out
}

func TestAnEditIsSentBackRevisedAndAccepted(t *testing.T) {
	ctx, b := context.Background(), newBench(t)
	must(t, b.Ask(ctx, handle, "pin the draft", "ana"))
	first := b.propose(t, 0, "Pin the draft", "It exists.", "It has three parts.")
	if first.Edit != 1 || first.Version != 1 || !strings.Contains(first.Diff, "- It exists.") || !strings.Contains(first.Diff, "+ It has three parts.") {
		t.Fatalf("receipt %+v", first)
	}
	if got := b.acceptance(t); got != "It exists." {
		t.Fatalf("proposing changed the spec to %q", got)
	}
	inbox, err := b.bus.Inbox(ctx, bus.InboxQuery{Actor: "ana", Tags: true})
	must(t, err)
	if !slices.ContainsFunc(inbox, func(e bus.InboxEntry) bool { return e.Message.ID == first.Message }) {
		t.Fatal("the proposal is not in the general's tags")
	}

	must(t, b.SendBack(ctx, handle, first.Message, "Two parts.", "ana"))
	jobs, err := b.bus.Inbox(ctx, bus.InboxQuery{Actor: "ana/commander"})
	must(t, err)
	if len(jobs) != 2 || !strings.Contains(jobs[0].Message.Text+jobs[1].Message.Text, "--edit 1") {
		t.Fatalf("the ask and the feedback did not both reach the commander: %+v", jobs)
	}
	refused(t, b.Accept(ctx, handle, first.Message, "ana"), "edit_decided")

	second := b.propose(t, 1, "Pin the draft", "It exists.", "It has two parts.")
	if second.Edit != 1 || second.Version != 2 {
		t.Fatalf("receipt %+v", second)
	}
	refused(t, b.Accept(ctx, handle, second.Message, "ana/commander"), "forbidden")
	must(t, b.Accept(ctx, handle, second.Message, "ana"))
	if got := b.acceptance(t); got != "It has two parts." {
		t.Fatalf("the spec says %q", got)
	}
	notes := b.notes(t)
	if got := statuses(notes); !slices.Equal(got, []State{SentBack, Accepted}) {
		t.Fatalf("statuses %v", got)
	}
	if notes[0].Text != "pin the draft" || notes[1].Text != "because" || notes[2].Text != "Two parts." || notes[2].Decision == nil || notes[2].Decision.Accepted {
		t.Fatalf("thread %+v", notes)
	}
	_, err = b.Propose(ctx, handle, Draft{Brief: b.brief(t, "two", "four"), Title: "x", Note: "y", Edit: 1, Author: "ana/commander"})
	refused(t, err, "edit_accepted")
}

func TestAnEditIsReplacedOrOutdated(t *testing.T) {
	ctx, b := context.Background(), newBench(t)
	b.propose(t, 0, "One", "It exists.", "One.")
	two := b.propose(t, 1, "One again", "It exists.", "One again.")
	other := b.propose(t, 0, "Another", "It exists.", "Another.")
	if other.Edit != 2 {
		t.Fatalf("receipt %+v", other)
	}
	must(t, b.Accept(ctx, handle, two.Message, "ana"))
	if got := statuses(b.notes(t)); !slices.Equal(got, []State{Replaced, Accepted, Outdated}) {
		t.Fatalf("statuses %v", got)
	}
	refused(t, b.Accept(ctx, handle, other.Message, "ana"), "edit_outdated")
	must(t, b.SendBack(ctx, handle, other.Message, "Rebase it.", "ana"))
}

func TestAProposalMustChangeAValidSpec(t *testing.T) {
	ctx, b := context.Background(), newBench(t)
	for name, c := range map[string]struct {
		draft Draft
		code  string
	}{
		"same":     {Draft{Brief: b.brief(t, "", ""), Title: "x", Note: "y"}, "no_change"},
		"no title": {Draft{Brief: b.brief(t, "", ""), Note: "y"}, "usage"},
		"no edit":  {Draft{Brief: b.brief(t, "It exists.", "z"), Title: "x", Note: "y", Edit: 4}, "not_found"},
	} {
		c.draft.Author = "ana/commander"
		_, err := b.Propose(ctx, handle, c.draft)
		t.Run(name, func(t *testing.T) { refused(t, err, c.code) })
	}
	_, err := b.Propose(ctx, handle, Draft{Brief: b.brief(t, "id: S02", "id: S01"), Title: "x", Note: "y", Author: "ana/commander"})
	if err == nil {
		t.Fatal("a brief with a repeated step id was proposed")
	}
}

func TestDiffsKeepTheirContextAndSurviveTheMessage(t *testing.T) {
	hs := hunks(
		mission.Mission{Title: "T", Steps: []mission.Step{{ID: "S01", Title: "Draft", Instructions: "a\nb\nc\nd", Checks: []string{"cmd: true"}}}},
		mission.Mission{Title: "T", Steps: []mission.Step{{ID: "S01", Title: "Draft", Instructions: "a\nb\nx\nd", Checks: []string{"cmd: true"}}, {ID: "S02", Title: "New"}}})
	if len(hs) != 2 || hs[0].Part != "S01 · Draft" || !slices.Equal(hs[0].Lines, []string{"  b", "- c", "+ x", "  d"}) {
		t.Fatalf("hunks %q", hs)
	}
	note, diff := split("edit #1 v1 · T\n\nwhy\n\nand more\n\n" + fence + "diff\n" + render(hs) + "\n" + fence)
	if got := hunksIn(diff); note != "why\n\nand more" || len(got) != 2 || !slices.Equal(got[0].Lines, hs[0].Lines) {
		t.Fatalf("note %q, hunks %q", note, got)
	}
}
