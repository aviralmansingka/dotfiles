package dispatch

import (
	"context"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/ports/bus"
)

func delegateTo(t *testing.T, f *dispatchFixture, text, profile string) (bus.Message, bus.DelegationResult) {
	t.Helper()
	source := f.say("commander", text)
	res, err := f.store.Delegate(context.Background(), bus.DelegateInput{
		Sender:    "aviral/commander",
		Recipient: "aviral/" + profile,
		Source:    source.ID,
		Channel:   "m/dotfiles/typing-spinner",
		Mission:   "dotfiles/typing-spinner",
	})
	must(t, err)
	return source, res[0]
}

func runDispatcher(t *testing.T, f *dispatchFixture, crew Crew, cfg Config) []bus.DispatchJob {
	t.Helper()
	d := New(f.store, cfg, fakeHarnesses, osproc.Starter{}, io.Discard)
	d.Crew = crew
	d.pickup = 300 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must(t, d.Run(ctx, true))
	jobs, err := f.store.DispatchJobs(context.Background())
	must(t, err)
	return jobs
}

func channelMessages(t *testing.T, f *dispatchFixture, channel string) []bus.Message {
	t.Helper()
	ms, err := f.store.Read(context.Background(), bus.ReadFilter{Channel: channel, Limit: 1000})
	must(t, err)
	return ms
}

func delegationNotices(t *testing.T, f *dispatchFixture, kind string, source int64) []bus.Message {
	t.Helper()
	var out []bus.Message
	for _, m := range channelMessages(t, f, bus.CommanderChannel) {
		if m.Labels["kind"] == kind && m.Labels["delegation.source"] == strconv.FormatInt(source, 10) {
			out = append(out, m)
		}
	}
	return out
}

func TestDelegationWakesIdleCaptainInRecordedSession(t *testing.T) {
	f := newDispatchFixture(t, "captain-typing-spinner")
	worktree := realDir(t)
	f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{
		"aviral/captain-typing-spinner": {Harness: "pi", Model: "opus", Cwd: worktree, Session: "captain-session-1", Machine: "lab"},
	}}
	source, res := delegateTo(t, f, "Fix PR #1116.", "captain-typing-spinner")
	jobs := f.once()
	if len(jobs) != 1 || jobs[0].State != "done" || jobs[0].Actor != "aviral/captain-typing-spinner" {
		t.Fatalf("jobs = %+v", jobs)
	}
	runs := f.runs()
	if len(runs) != 1 || runs[0].bin != "pi" || runs[0].flag("--session") != "captain-session-1" || runs[0].cwd != worktree {
		t.Fatalf("runs = %+v", runs)
	}
	prompt := runs[0].argv[len(runs[0].argv)-1]
	if !strings.Contains(prompt, "resumed your last session") || !strings.Contains(prompt, "Fix PR #1116.") {
		t.Fatalf("prompt = %s", prompt)
	}
	delivered := f.replies(res.Delegation.Delivery)
	if len(delivered) != 1 || delivered[0].Author != "aviral/captain-typing-spinner" || delivered[0].ReplyTo != res.Delegation.Delivery {
		t.Fatalf("replies = %+v", delivered)
	}
	acks := delegationNotices(t, f, "delegation-ack", source.ID)
	if len(acks) != 1 || acks[0].Author != "aviral/commander" || acks[0].Labels["delegation.reply"] != strconv.FormatInt(delivered[0].ID, 10) || acks[0].Labels["delegation.delivery"] != strconv.FormatInt(res.Delegation.Delivery, 10) || !strings.Contains(acks[0].Text, "#"+strconv.FormatInt(delivered[0].ID, 10)) || !strings.Contains(acks[0].Text, "captain-typing-spinner") {
		t.Fatalf("acks = %+v", acks)
	}
	del, err := f.store.DelegationByDelivery(context.Background(), res.Delegation.Delivery)
	must(t, err)
	if del.State != bus.DelegationAcknowledged {
		t.Fatalf("state = %q", del.State)
	}
	if got := len(channelMessages(t, f, "m/dotfiles/typing-spinner")); got != 2 {
		t.Fatalf("mission channel messages = %d, want delivery and one reply", got)
	}
}

func TestDelegationDeliversToLiveSessionWithoutStartingAnother(t *testing.T) {
	f := newDispatchFixture(t, "captain-typing-spinner")
	worktree := realDir(t)
	f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{
		"aviral/captain-typing-spinner": {Harness: "pi", Cwd: worktree, Session: "captain-session-1", Machine: "lab"},
	}}
	ctx := context.Background()
	must(t, f.store.SetPresence(ctx, "aviral/captain-typing-spinner", 30*time.Second))
	source, res := delegateTo(t, f, "Ask the captain of dotfiles/typing-spinner for an update.", "captain-typing-spinner")
	if jobs := f.once(); len(jobs) != 0 || len(f.runs()) != 0 {
		t.Fatalf("a live session got dispatched again: jobs=%+v runs=%+v", jobs, f.runs())
	}
	again, err := f.store.Delegate(ctx, bus.DelegateInput{Sender: "aviral/commander", Recipient: "aviral/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})
	must(t, err)
	if !again[0].Duplicate || again[0].Delegation.Delivery != res.Delegation.Delivery {
		t.Fatalf("retry = %+v", again)
	}
	if jobs := f.once(); len(jobs) != 0 || len(f.runs()) != 0 || len(channelMessages(t, f, "m/dotfiles/typing-spinner")) != 1 {
		t.Fatalf("retry started another session or duplicated delivery: jobs=%+v runs=%+v", jobs, f.runs())
	}
	reply := f.post("aviral/captain-typing-spinner", strconv.FormatInt(res.Delegation.Delivery, 10), "The spinner is fixed.", true)
	acks := delegationNotices(t, f, "delegation-ack", source.ID)
	if len(acks) != 1 || acks[0].Labels["delegation.reply"] != strconv.FormatInt(reply.ID, 10) || !strings.Contains(acks[0].Text, "#"+strconv.FormatInt(reply.ID, 10)) {
		t.Fatalf("acks = %+v", acks)
	}
	if len(f.runs()) != 0 {
		t.Fatalf("a live reply launched a harness: %+v", f.runs())
	}
	del, err := f.store.DelegationByDelivery(ctx, res.Delegation.Delivery)
	must(t, err)
	if del.State != bus.DelegationAcknowledged {
		t.Fatalf("state = %q", del.State)
	}
	must(t, f.store.SetPresence(ctx, "aviral/captain-typing-spinner", 0))
	if jobs := f.once(); len(jobs) != 0 || len(f.runs()) != 0 {
		t.Fatalf("an acknowledged delivery started another session: jobs=%+v runs=%+v", jobs, f.runs())
	}
}

func TestDelegationResumesTrooperOnOwningHostOnly(t *testing.T) {
	f := newDispatchFixture(t, "trooper-typing-spinner-1")
	worktree := realDir(t)
	wake := map[string]Wake{
		"aviral/trooper-typing-spinner-1": {Harness: "claude", Model: "sonnet", Cwd: worktree, Session: "recorded-trooper-session", Machine: "srv717581"},
	}
	source, res := delegateTo(t, f, "Ask trooper-typing-spinner-1 to check CI.", "trooper-typing-spinner-1")
	jobs := runDispatcher(t, f, fakeCrew{here: "lab", wakes: wake}, f.cfg)
	if len(jobs) != 1 || jobs[0].State != "queued" || jobs[0].Tries != 0 || len(f.runs()) != 0 {
		t.Fatalf("the wrong host claimed the job: jobs=%+v runs=%+v", jobs, f.runs())
	}
	jobs = runDispatcher(t, f, fakeCrew{here: "srv717581", wakes: wake}, f.cfg)
	if len(jobs) != 1 || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v", jobs)
	}
	runs := f.runs()
	if len(runs) != 1 || runs[0].bin != "claude" || runs[0].flag("--model") != "sonnet" || runs[0].flag("--session") != "recorded-trooper-session" || runs[0].cwd != worktree || !strings.Contains(runs[0].argv[len(runs[0].argv)-1], "Ask trooper-typing-spinner-1 to check CI.") {
		t.Fatalf("runs = %+v", runs)
	}
	if replies := f.replies(res.Delegation.Delivery); len(replies) != 1 || replies[0].Author != "aviral/trooper-typing-spinner-1" {
		t.Fatalf("replies = %+v", replies)
	}
	if acks := delegationNotices(t, f, "delegation-ack", source.ID); len(acks) != 1 || acks[0].Labels["delegation.target"] != "aviral/trooper-typing-spinner-1" {
		t.Fatalf("acks = %+v", acks)
	}
}

func TestDelegationReportsBlockerInCommanderChannel(t *testing.T) {
	for _, tc := range []struct {
		name  string
		here  string
		actor string
		wake  Wake
		host  string
		want  string
	}{
		{
			name: "missing checkout", here: "lab", actor: "captain-typing-spinner",
			wake: Wake{Harness: "pi", Cwd: "/gone", Session: "captain-session-1", Machine: "lab", Unavailable: "its worktree /gone no longer exists (mission dotfiles/typing-spinner is succeeded)"},
			host: "lab", want: "/gone",
		},
		{
			name: "missing session", here: "lab", actor: "captain-typing-spinner",
			wake: Wake{Harness: "pi", Cwd: realDir(t), Machine: "lab"},
			host: "lab", want: "no recorded session",
		},
		{
			name: "host unavailable", here: "srv717581", actor: "trooper-typing-spinner-1",
			wake: Wake{Harness: "claude", Cwd: realDir(t), Session: "trooper-session", Machine: "srv717581", Unavailable: "host srv717581 is unavailable"},
			host: "srv717581", want: "host srv717581 is unavailable",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDispatchFixture(t, tc.actor)
			f.crew = fakeCrew{here: tc.here, wakes: map[string]Wake{"aviral/" + tc.actor: tc.wake}}
			source, res := delegateTo(t, f, "Ask "+tc.actor+" for an update.", tc.actor)
			jobs := f.once()
			if len(jobs) != 1 || jobs[0].State != "failed" || len(f.runs()) != 0 {
				t.Fatalf("jobs=%+v runs=%+v", jobs, f.runs())
			}
			if replies := f.replies(res.Delegation.Delivery); len(replies) != 0 {
				t.Fatalf("blocked delivery posted as a clone reply: %+v", replies)
			}
			blocked := delegationNotices(t, f, "delegation-blocked", source.ID)
			if len(blocked) != 1 || blocked[0].Author != "aviral/commander" || blocked[0].Labels["delegation.target"] != "aviral/"+tc.actor || blocked[0].Labels["delegation.host"] != tc.host || !strings.Contains(blocked[0].Text, tc.actor) || !strings.Contains(blocked[0].Text, tc.host) || !strings.Contains(blocked[0].Text, tc.want) {
				t.Fatalf("blocked = %+v", blocked)
			}
			if acks := delegationNotices(t, f, "delegation-ack", source.ID); len(acks) != 0 {
				t.Fatalf("blocked delivery got an acknowledgment: %+v", acks)
			}
			del, err := f.store.DelegationByDelivery(context.Background(), res.Delegation.Delivery)
			must(t, err)
			if del.State != bus.DelegationBlocked {
				t.Fatalf("state = %q", del.State)
			}
		})
	}
}

func TestCompetingDispatchersRunDelegatedDeliveryOnce(t *testing.T) {
	f := newDispatchFixture(t, "captain-typing-spinner")
	worktree := realDir(t)
	crew := fakeCrew{here: "lab", wakes: map[string]Wake{
		"aviral/captain-typing-spinner": {Harness: "pi", Cwd: worktree, Session: "captain-session-1", Machine: "lab"},
	}}
	f.crew = crew
	f.cfg.Cwd = worktree
	t.Setenv("FAKE_DELAY", "0.2")
	source, res := delegateTo(t, f, "Ask the captain for an update.", "captain-typing-spinner")
	again, err := f.store.Delegate(context.Background(), bus.DelegateInput{Sender: "aviral/commander", Recipient: "aviral/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})
	must(t, err)
	if !again[0].Duplicate || again[0].Delegation.Delivery != res.Delegation.Delivery {
		t.Fatalf("retry = %+v", again)
	}
	var wg sync.WaitGroup
	for range 2 {
		d := New(f.store, f.cfg, fakeHarnesses, osproc.Starter{}, io.Discard)
		d.Crew = crew
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer cancel()
			must(t, d.Run(ctx, true))
		}()
	}
	wg.Wait()
	jobs, err := f.store.DispatchJobs(context.Background())
	must(t, err)
	if len(jobs) != 1 || jobs[0].State != "done" || len(f.runs()) != 1 {
		t.Fatalf("jobs=%+v runs=%+v", jobs, f.runs())
	}
	if ms := channelMessages(t, f, "m/dotfiles/typing-spinner"); len(ms) != 2 {
		t.Fatalf("delivery or reply duplicated: %+v", ms)
	}
	if replies := f.replies(res.Delegation.Delivery); len(replies) != 1 {
		t.Fatalf("replies = %+v", replies)
	}
	if acks := delegationNotices(t, f, "delegation-ack", source.ID); len(acks) != 1 {
		t.Fatalf("acks = %+v", acks)
	}
}
