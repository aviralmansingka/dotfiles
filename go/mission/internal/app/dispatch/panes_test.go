package dispatch

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

type fakePanes func(actor string, w Wake) error

func (p fakePanes) Wake(actor string, w Wake) error { return p(actor, w) }

func paneFixture(t *testing.T, harness string) (*dispatchFixture, Wake) {
	f := newDispatchFixture(t, "trooper-smoke-1")
	w := Wake{Harness: harness, Cwd: realDir(t), Session: "/s/old.jsonl", Machine: "lab"}
	f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{"aviral/trooper-smoke-1": w}}
	return f, w
}

func (f *dispatchFixture) reads(actor string) {
	unread, err := f.store.Inbox(context.Background(), bus.InboxQuery{Actor: actor, UnreadOnly: true})
	must(f.t, err)
	for _, e := range unread {
		_, err = f.store.MarkRead(context.Background(), actor, []int64{e.Message.ID})
		must(f.t, err)
	}
}

func TestDispatchLeavesATaggedTrooperToItsRexPane(t *testing.T) {
	f, w := paneFixture(t, "pi")
	woken := 0
	f.panes = fakePanes(func(actor string, got Wake) error {
		woken++
		if actor != "aviral/trooper-smoke-1" || got != w {
			t.Errorf("woke %s with %+v", actor, got)
		}
		f.reads(actor)
		return nil
	})
	m := f.say("m/sandbox/smoke", "@trooper-smoke-1 why this way?")
	jobs := f.once()
	if len(jobs) != 1 || jobs[0].State != "done" || woken != 1 {
		t.Fatalf("woken %d times, jobs = %+v", woken, jobs)
	}
	if len(f.runs()) != 0 || len(f.replies(m.ID)) != 0 {
		t.Fatal("dispatch answered for a trooper that answers from its pane")
	}
}

func TestDispatchSaysWhenThePaneNeverPicksUp(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"rex refuses":  {errors.New("rex session.list failed: no Rex server"), "couldn't start: rex session.list failed: no Rex server"},
		"nobody reads": {nil, "couldn't start: its Rex pane did not pick up the message within 300ms"},
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := paneFixture(t, "pi")
			f.panes = fakePanes(func(string, Wake) error { return c.err })
			m := f.say("m/sandbox/smoke", "@trooper-smoke-1 why this way?")
			jobs, replies := f.once(), f.replies(m.ID)
			if len(jobs) != 1 || jobs[0].State != "failed" || jobs[0].Tries != 3 || len(f.runs()) != 0 {
				t.Fatalf("jobs = %+v, runs = %+v", jobs, f.runs())
			}
			if len(replies) != 1 || !strings.HasSuffix(replies[0].Text, c.want) {
				t.Fatalf("replies = %+v", replies)
			}
		})
	}
}

func TestDispatchAnswersHeadlessForAHarnessThatDoesNotWatchTheBus(t *testing.T) {
	f, _ := paneFixture(t, "claude")
	f.panes = fakePanes(func(string, Wake) error { t.Error("woke a pane"); return nil })
	m := f.say("m/sandbox/smoke", "@trooper-smoke-1 why this way?")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "done" || len(f.replies(m.ID)) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
}
