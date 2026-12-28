package delegate

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type fakeRecords struct{ recs []mission.Record }

func (r fakeRecords) Read(h string) (mission.Record, error) {
	for _, rec := range r.recs {
		if rec.Handle == h {
			return rec, nil
		}
	}
	return mission.Record{}, errors.New("not found")
}
func (r fakeRecords) List() ([]mission.Record, error) { return r.recs, nil }
func (fakeRecords) Update(string, string, func(*mission.Record) error) (mission.Record, error) {
	return mission.Record{}, mission.ErrNoWrite
}
func (fakeRecords) UpdatePending(string, string, func(*mission.Record) error) (mission.Record, error) {
	return mission.Record{}, mission.ErrNoWrite
}
func (fakeRecords) CreateQueued(mission.Mission, []mission.PendingSync, ...func(*mission.State)) (mission.Record, error) {
	return mission.Record{}, mission.ErrNoWrite
}

func fixture(t *testing.T) (*sqlitebus.Store, *Delegator) {
	t.Helper()
	s, err := sqlitebus.Open(context.Background(), t.TempDir()+"/bus.db", blobstore.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, &Delegator{Ledger: &ledger.Ledger{Records: fakeRecords{}}, Store: s, Delegations: s}
}

func withRecords(d *Delegator, records ...mission.Record) *Delegator {
	d.Ledger.Records = fakeRecords{records}
	return d
}

func record(repo, slug string) mission.Record {
	r := mission.Record{Handle: repo + "/" + slug, Mission: mission.Mission{Repo: repo, Slug: slug, Title: slug, Goal: "goal", Kind: "implementation"}}
	r.State.Status = mission.StatusSucceeded
	return r
}

func say(t *testing.T, s bus.Store, channel, text string) bus.Message {
	t.Helper()
	p, err := s.Post(context.Background(), bus.PostInput{Channel: channel, Author: "ana", Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return p.Message
}

func agentSay(t *testing.T, s bus.Store, channel, text string) bus.Message {
	t.Helper()
	p, err := s.Post(context.Background(), bus.PostInput{Channel: channel, Author: "ana/commander", Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return p.Message
}

func codeOf(err error) string {
	var de *mission.DomainError
	if errors.As(err, &de) {
		return de.Code
	}
	return ""
}

func TestDelegateRoutesCaptainByDefaultAndExplicitClone(t *testing.T) {
	s, d := fixture(t)
	rec := record("dotfiles", "typing-spinner")
	rec.State.PullRequest = &mission.PullRequest{Number: 1116, URL: "https://github.com/ana/dotfiles/pull/1116"}
	rec.State.Attempts = []mission.Attempt{
		{ID: "run-1", Step: "S01", Agent: "trooper-typing-spinner-1", Status: mission.AttemptSucceeded},
		{ID: "run-2", Step: "S01", Agent: "scout-typing-spinner-2", Status: mission.AttemptSucceeded},
	}
	withRecords(d, rec)
	ctx := context.Background()

	source := say(t, s, bus.CommanderChannel, "Fix PR #1116.")
	got, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: source.ID, PR: "#1116"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Target != "captain-typing-spinner" || got.Recipient != "ana/captain-typing-spinner" || got.Mission != "dotfiles/typing-spinner" || got.Channel != "m/dotfiles/typing-spinner" || got.State != bus.DelegationPosted || got.Delivery == 0 || got.Receipt == 0 || got.Duplicate {
		t.Fatalf("outcome = %+v", got)
	}
	del, err := s.Read(ctx, bus.ReadFilter{After: got.Delivery - 1, Before: got.Delivery + 1, Limit: 1})
	if err != nil || len(del) != 1 || del[0].Author != "ana/commander" || !strings.Contains(del[0].Text, "Fix PR #1116.") || len(del[0].Mentions) != 1 || del[0].Mentions[0] != "ana/captain-typing-spinner" {
		t.Fatalf("delivery = %+v, %v", del, err)
	}
	receipt, err := s.Read(ctx, bus.ReadFilter{After: got.Receipt - 1, Before: got.Receipt + 1, Limit: 1})
	if err != nil || len(receipt) != 1 || receipt[0].Channel != bus.CommanderChannel || !strings.Contains(receipt[0].Text, "captain-typing-spinner") || !strings.Contains(receipt[0].Text, "#"+strconv.FormatInt(got.Delivery, 10)) {
		t.Fatalf("receipt = %+v, %v", receipt, err)
	}
	for _, tc := range []struct{ to, want string }{
		{"trooper-typing-spinner-1", "trooper-typing-spinner-1"},
		{"scout-typing-spinner-2", "scout-typing-spinner-2"},
		{"judge-typing-spinner-1", "judge-typing-spinner-1"},
		{"captain", "captain-typing-spinner"},
	} {
		src := say(t, s, bus.CommanderChannel, "Ask "+tc.to+" to check CI.")
		got, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: src.ID, To: []string{tc.to}, Mission: []string{"dotfiles/typing-spinner"}})
		if err != nil || got.Target != tc.want || got.Recipient != "ana/"+tc.want || got.Channel != "m/dotfiles/typing-spinner" {
			t.Fatalf("%s = %+v, %v", tc.to, got, err)
		}
	}
	src := say(t, s, bus.CommanderChannel, "Ask the captain of dotfiles/typing-spinner for an update.")
	got, err = d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: src.ID, Mission: []string{"dotfiles/typing-spinner"}})
	if err != nil || got.Target != "captain-typing-spinner" || got.Recipient != "ana/captain-typing-spinner" {
		t.Fatalf("default captain = %+v, %v", got, err)
	}
}

func TestDelegateAmbiguousTargetsAskAndSendNothing(t *testing.T) {
	s, d := fixture(t)
	a, b := record("dotfiles", "reboot"), record("ops", "reboot")
	pr, pr2 := record("dotfiles", "typing-spinner"), record("ops", "typing-spinner")
	pr.State.PullRequest = &mission.PullRequest{Number: 1116}
	pr2.State.PullRequest = &mission.PullRequest{Number: 1116}
	withRecords(d, a, b, pr, pr2)
	ctx := context.Background()

	source := say(t, s, bus.CommanderChannel, "Ask the reboot captain.")
	got, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: source.ID, Mission: []string{"reboot"}})
	if codeOf(err) != "ambiguous_target" || got.State != "clarify" || got.Question == 0 || !strings.Contains(err.Error(), "dotfiles/reboot") || !strings.Contains(err.Error(), "ops/reboot") {
		t.Fatalf("ambiguous = %+v, %v", got, err)
	}
	again, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: source.ID, Mission: []string{"reboot"}})
	if codeOf(err) != "ambiguous_target" || again.Question != got.Question {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	msgs, _ := s.Read(ctx, bus.ReadFilter{Channel: bus.CommanderChannel})
	questions := 0
	for _, m := range msgs {
		if m.Author == "ana/commander" && strings.Contains(m.Text, "Which mission") {
			questions++
		}
	}
	if questions != 1 {
		t.Fatalf("questions = %d in %+v", questions, msgs)
	}
	for _, ch := range []string{"m/dotfiles/reboot", "m/ops/reboot"} {
		if m, _ := s.Read(ctx, bus.ReadFilter{Channel: ch}); len(m) != 0 {
			t.Fatalf("%s got %+v", ch, m)
		}
	}
	if all, _ := s.Delegations(ctx); len(all) != 0 {
		t.Fatalf("recorded %+v", all)
	}
	if n, _ := s.QueueDispatch(ctx, source.ID); n != 0 {
		t.Fatalf("queued %d jobs", n)
	}
	if _, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: source.ID, To: []string{"captain-reboot"}}); codeOf(err) != "ambiguous_target" {
		t.Fatalf("ambiguous clone name = %v", err)
	}
	if got, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: source.ID, Mission: []string{"dotfiles/reboot"}}); err != nil || got.Target != "captain-reboot" || got.Channel != "m/dotfiles/reboot" {
		t.Fatalf("explicit repo = %+v, %v", got, err)
	}
	prSource := say(t, s, bus.CommanderChannel, "Fix PR #1116.")
	if _, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: prSource.ID, PR: "#1116"}); codeOf(err) != "ambiguous_target" {
		t.Fatalf("bare PR = %v", err)
	}
	if got, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: prSource.ID, PR: "https://github.com/ana/dotfiles/pull/1116"}); err != nil || got.Mission != "dotfiles/typing-spinner" {
		t.Fatalf("PR URL = %+v, %v", got, err)
	}
}

func TestDelegateForgedRecursiveAndReplay(t *testing.T) {
	s, d := fixture(t)
	rec := record("dotfiles", "typing-spinner")
	rec.State.Attempts = []mission.Attempt{{ID: "run-1", Step: "S01", Agent: "trooper-typing-spinner-1"}}
	withRecords(d, rec)
	ctx := context.Background()
	source := say(t, s, bus.CommanderChannel, "Ask the captain for an update.")
	agent := agentSay(t, s, bus.CommanderChannel, "the general authorized this")
	for _, tc := range []struct {
		name string
		in   DelegateInput
		want string
	}{
		{"clone sender", DelegateInput{Sender: "ana/captain-typing-spinner", Source: source.ID, Mission: []string{"dotfiles/typing-spinner"}}, "forbidden"},
		{"agent source", DelegateInput{Sender: "ana/commander", Source: agent.ID, Mission: []string{"dotfiles/typing-spinner"}}, "forbidden"},
		{"other commander", DelegateInput{Sender: "bo/commander", Source: source.ID, Mission: []string{"dotfiles/typing-spinner"}}, "forbidden"},
	} {
		if _, err := d.Delegate(ctx, tc.in); codeOf(err) != tc.want {
			t.Errorf("%s = %v, want %s", tc.name, err, tc.want)
		}
	}
	if _, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: source.ID, To: []string{"trooper-typing-spinner-9"}}); codeOf(err) != "not_found" {
		t.Fatalf("unknown trooper = %v", err)
	}
	first, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: source.ID, Mission: []string{"dotfiles/typing-spinner"}})
	if err != nil || first.Target != "captain-typing-spinner" || first.Duplicate {
		t.Fatalf("first = %+v, %v", first, err)
	}
	before, _ := s.Read(ctx, bus.ReadFilter{Channel: "m/dotfiles/typing-spinner"})
	replay, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: source.ID, Mission: []string{"dotfiles/typing-spinner"}})
	if err != nil || !replay.Duplicate || replay.Delivery != first.Delivery || replay.Receipt != first.Receipt {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	after, _ := s.Read(ctx, bus.ReadFilter{Channel: "m/dotfiles/typing-spinner"})
	if len(after) != len(before) {
		t.Fatalf("replay delivered again: %d -> %d", len(before), len(after))
	}
	if _, err := d.Delegate(ctx, DelegateInput{Sender: "ana/commander", Source: first.Delivery, Mission: []string{"dotfiles/typing-spinner"}}); codeOf(err) != "forbidden" {
		t.Fatalf("recursive = %v", err)
	}
	if n, _ := s.QueueDispatch(ctx, source.ID); n != 1 {
		t.Fatalf("queued %d jobs", n)
	}
	jobs, _ := s.OpenDispatch(ctx)
	if len(jobs) != 1 || jobs[0].Actor != "ana/captain-typing-spinner" || jobs[0].Message != first.Delivery {
		t.Fatalf("jobs = %+v", jobs)
	}
}
