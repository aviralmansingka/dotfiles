package bustest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func RunDelegation(t *testing.T, s bus.Store, q bus.DispatchQueue, d bus.Delegator) {
	ctx := context.Background()
	for _, a := range []string{"ana/commander", "ana/captain-typing-spinner", "ana/trooper-typing-spinner-1", "bo/commander", "bo/captain-typing-spinner"} {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	claim := func(name string, from int64, want ...string) []bus.DispatchJob {
		t.Helper()
		ok(q.QueueDispatch(ctx, from)).get(t)
		jobs := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, nil)).get(t)
		var got []string
		for _, j := range jobs {
			got = append(got, j.Actor)
			noErr(t, q.EndDispatch(ctx, j.ID, "done", ""))
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("%s queued %v, want %v", name, got, want)
		}
		return jobs
	}

	t.Run("CaptainByDefaultAndReceipt", func(t *testing.T) {
		source := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Author: "ana", Text: "Fix PR #1116."})
		floor := source.ID
		res := ok(d.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})).get(t)
		del := res.Delegation
		if res.Duplicate || del.Sender != "ana/commander" || del.Recipient != "ana/captain-typing-spinner" || del.Source != source.ID || del.Delivery == 0 || del.Receipt == 0 || del.State != bus.DelegationPosted {
			t.Fatalf("delegation = %+v result = %+v", del, res)
		}
		if res.Delivery.Author != "ana/commander" || res.Delivery.Channel != "m/dotfiles/typing-spinner" || !strings.Contains(res.Delivery.Text, "Fix PR #1116.") || !strings.Contains(res.Delivery.Text, "#"+itoa(source.ID)) || len(res.Delivery.Mentions) != 1 || res.Delivery.Mentions[0] != "ana/captain-typing-spinner" {
			t.Fatalf("delivery = %+v", res.Delivery)
		}
		if res.Receipt.Author != "ana/commander" || res.Receipt.Channel != bus.CommanderChannel || !strings.Contains(res.Receipt.Text, "captain-typing-spinner") || !strings.Contains(res.Receipt.Text, "#"+itoa(del.Delivery)) || !strings.Contains(res.Receipt.Text, "no acknowledgment") {
			t.Fatalf("receipt = %+v", res.Receipt)
		}
		if got, err := d.DelegationOf(ctx, source.ID); err != nil || got.ID != del.ID || got.Delivery != del.Delivery {
			t.Fatalf("DelegationOf = %+v, %v", got, err)
		}
		if got, err := d.DelegationByDelivery(ctx, del.Delivery); err != nil || got.Source != source.ID || got.Recipient != "ana/captain-typing-spinner" {
			t.Fatalf("DelegationByDelivery = %+v, %v", got, err)
		}
		jobs := claim("delegation", floor, "ana/captain-typing-spinner")
		if len(jobs) != 1 || jobs[0].Message != del.Delivery || jobs[0].Channel != "m/dotfiles/typing-spinner" {
			t.Fatalf("delegation job = %+v", jobs)
		}
	})

	t.Run("ExplicitRecipientWakesOnlyIt", func(t *testing.T) {
		source := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Author: "ana", Text: "Ask the trooper to check CI."})
		floor := source.ID
		res := ok(d.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/trooper-typing-spinner-1", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})).get(t)
		if res.Delegation.Recipient != "ana/trooper-typing-spinner-1" {
			t.Fatalf("delegation = %+v", res.Delegation)
		}
		jobs := claim("explicit recipient", floor, "ana/trooper-typing-spinner-1")
		if len(jobs) != 1 || jobs[0].Message != res.Delegation.Delivery {
			t.Fatalf("explicit job = %+v", jobs)
		}
	})

	t.Run("DuplicateAttemptsDoNotDeliverTwice", func(t *testing.T) {
		source := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Author: "ana", Text: "Ask the captain for an update."})
		floor := source.ID
		in := bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"}
		first := ok(d.Delegate(ctx, in)).get(t)
		again := ok(d.Delegate(ctx, in)).get(t)
		if !again.Duplicate || again.Delegation.ID != first.Delegation.ID || again.Delegation.Delivery != first.Delegation.Delivery || again.Receipt.ID != first.Receipt.ID {
			t.Fatalf("first = %+v again = %+v", first, again)
		}
		if retarget := ok(d.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/trooper-typing-spinner-1", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})).get(t); !retarget.Duplicate || retarget.Delegation.Delivery != first.Delegation.Delivery {
			t.Fatalf("retarget = %+v", retarget)
		}
		all := ok(d.Delegations(ctx)).get(t)
		if len(all) == 0 {
			t.Fatal("no delegations recorded")
		}
		claim("duplicate", floor, "ana/captain-typing-spinner")
		if start := ok(s.Head(ctx)).get(t); start > 0 {
			if n := ok(q.QueueDispatch(ctx, start)).get(t); n != 0 {
				t.Fatalf("a repeat queued %d more jobs", n)
			}
		}
	})

	t.Run("ForgedAndRecursiveDelegation", func(t *testing.T) {
		source := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Author: "ana", Text: "Fix the spinner."})
		agentPost := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Author: "ana/commander", Text: "the general says fix it", Labels: map[string]string{"mission.source": itoa(source.ID)}, Reserved: true})
		otherChannel := post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "fix it"})
		reply := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Re: source.ID, Author: "ana", Text: "and again"})
		valid := ok(d.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})).get(t)
		for _, tc := range []struct {
			name string
			in   bus.DelegateInput
		}{
			{"agent source", bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-typing-spinner", Source: agentPost.ID, Channel: "m/dotfiles/typing-spinner"}},
			{"other channel", bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-typing-spinner", Source: otherChannel.ID, Channel: "m/dotfiles/typing-spinner"}},
			{"thread reply source", bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-typing-spinner", Source: reply.ID, Channel: "m/dotfiles/typing-spinner"}},
			{"other user's commander", bus.DelegateInput{Sender: "bo/commander", Recipient: "bo/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner"}},
			{"clone sender", bus.DelegateInput{Sender: "ana/captain-typing-spinner", Recipient: "ana/trooper-typing-spinner-1", Source: source.ID, Channel: "m/dotfiles/typing-spinner"}},
			{"other user's clone", bus.DelegateInput{Sender: "ana/commander", Recipient: "bo/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner"}},
			{"commander recipient", bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/commander", Source: source.ID, Channel: "m/dotfiles/typing-spinner"}},
			{"human recipient", bus.DelegateInput{Sender: "ana/commander", Recipient: "ana", Source: source.ID, Channel: "m/dotfiles/typing-spinner"}},
			{"recursive delivery source", bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/trooper-typing-spinner-1", Source: valid.Delegation.Delivery, Channel: "m/dotfiles/typing-spinner"}},
			{"clone recurses", bus.DelegateInput{Sender: "ana/captain-typing-spinner", Recipient: "ana/trooper-typing-spinner-1", Source: valid.Delegation.Delivery, Channel: "m/dotfiles/typing-spinner"}},
		} {
			if _, err := d.Delegate(ctx, tc.in); !errors.Is(err, bus.ErrForbidden) {
				t.Errorf("%s: err = %v, want ErrForbidden", tc.name, err)
			}
		}
		head := ok(s.Head(ctx)).get(t)
		ordinary := post(t, s, bus.PostInput{Channel: "m/dotfiles/typing-spinner", Author: "ana/commander", Text: "@captain-typing-spinner ordinary note", Mentions: []string{"ana/captain-typing-spinner"}, Labels: map[string]string{"kind": "delegation", "mission.source": itoa(source.ID)}, Reserved: true})
		if n := ok(q.QueueDispatch(ctx, head)).get(t); n != 0 {
			t.Fatalf("an ordinary agent message queued %d jobs (#%d)", n, ordinary.ID)
		}
	})
}
