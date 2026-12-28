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
		res := ok(d.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})).get(t)[0]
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
		res := ok(d.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/trooper-typing-spinner-1", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})).get(t)[0]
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
		first := ok(d.Delegate(ctx, in)).get(t)[0]
		again := ok(d.Delegate(ctx, in)).get(t)[0]
		if !again.Duplicate || again.Delegation.ID != first.Delegation.ID || again.Delegation.Delivery != first.Delegation.Delivery || again.Receipt.ID != first.Receipt.ID {
			t.Fatalf("first = %+v again = %+v", first, again)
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

	t.Run("OneMessageReachesSeveralOnce", func(t *testing.T) {
		source := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Author: "ana", Text: "Ask both for a status."})
		to := func(profile, mission string) bus.DelegateInput {
			return bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/" + profile, Source: source.ID, Channel: "m/" + mission, Mission: mission}
		}
		captain, trooper := to("captain-typing-spinner", "dotfiles/typing-spinner"), to("trooper-typing-spinner-1", "dotfiles/typing-spinner")
		namesake := to("captain-typing-spinner", "ops/typing-spinner")
		first := ok(d.Delegate(ctx, trooper, captain, captain)).get(t)
		if len(first) != 2 || first[0].Delegation.Recipient != captain.Recipient || first[1].Delegation.Recipient != trooper.Recipient || first[0].Delivery.ID == first[1].Delivery.ID || first[0].Receipt.ID != first[1].Receipt.ID {
			t.Fatalf("first = %+v", first)
		}
		for _, want := range []string{"@captain-typing-spinner", "@trooper-typing-spinner-1", "#" + itoa(first[0].Delivery.ID), "#" + itoa(first[1].Delivery.ID)} {
			if !strings.Contains(first[0].Receipt.Text, want) {
				t.Fatalf("receipt lacks %s: %s", want, first[0].Receipt.Text)
			}
		}
		again := ok(d.Delegate(ctx, captain, trooper)).get(t)
		if len(again) != 2 || !again[0].Duplicate || !again[1].Duplicate || again[0].Delivery.ID != first[0].Delivery.ID || again[1].Receipt.ID != first[1].Receipt.ID {
			t.Fatalf("again = %+v", again)
		}
		more := ok(d.Delegate(ctx, captain, namesake)).get(t)
		if len(more) != 2 || !more[0].Duplicate || more[1].Duplicate || more[1].Delivery.Channel != "m/ops/typing-spinner" || more[1].Receipt.ID == first[0].Receipt.ID || strings.Contains(more[1].Receipt.Text, itoa(first[0].Delivery.ID)) {
			t.Fatalf("more = %+v", more)
		}
		claim("several", source.ID, "ana/captain-typing-spinner", "ana/trooper-typing-spinner-1", "ana/captain-typing-spinner")
		for _, r := range first {
			post(t, s, bus.PostInput{Channel: r.Delivery.Channel, Re: r.Delivery.ID, Author: r.Delegation.Recipient, Text: "On track."})
		}
		_, _, err := d.(bus.DelegationBlocker).BlockDelegation(ctx, more[1].Delivery.ID, "lab", "gone")
		noErr(t, err)
		notices := map[string]int{}
		for _, m := range ok(s.Read(ctx, bus.ReadFilter{Channel: bus.CommanderChannel, After: source.ID, Limit: 1000})).get(t) {
			notices[m.Labels["kind"]]++
		}
		if notices["delegation"] != 2 || notices["delegation-ack"] != 2 || notices["delegation-blocked"] != 1 {
			t.Fatalf("notices = %v, want two receipts, two acknowledgments and one blocker", notices)
		}
		other := captain
		other.Source = first[0].Delivery.ID
		if _, err := d.Delegate(ctx, captain, other); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("two messages in one delegation: %v", err)
		}
	})

	t.Run("ForgedAndRecursiveDelegation", func(t *testing.T) {
		source := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Author: "ana", Text: "Fix the spinner."})
		agentPost := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Author: "ana/commander", Text: "the general says fix it", Labels: map[string]string{"mission.source": itoa(source.ID)}, Reserved: true})
		otherChannel := post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "fix it"})
		reply := post(t, s, bus.PostInput{Channel: bus.CommanderChannel, Re: source.ID, Author: "ana", Text: "and again"})
		valid := ok(d.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})).get(t)[0]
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

	chat := bus.CommanderChat("Mission Control")
	t.Run("RecipientReplyAcknowledgesOnce", func(t *testing.T) {
		source := post(t, s, bus.PostInput{Channel: chat, Author: "ana", Text: "Check the spinner."})
		res := ok(d.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/trooper-typing-spinner-1", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})).get(t)[0]
		if res.Receipt.Channel != chat {
			t.Fatalf("receipt = %+v, want it in %s", res.Receipt, chat)
		}
		reply := post(t, s, bus.PostInput{Channel: "m/dotfiles/typing-spinner", Re: res.Delegation.Delivery, Author: res.Delegation.Recipient, Text: "CI is green."})
		got := ok(d.DelegationByDelivery(ctx, res.Delegation.Delivery)).get(t)
		if got.State != bus.DelegationAcknowledged {
			t.Fatalf("state = %q, want %q", got.State, bus.DelegationAcknowledged)
		}
		acks := 0
		for _, m := range ok(s.Read(ctx, bus.ReadFilter{Channel: chat, Limit: 1000})).get(t) {
			if m.Labels["kind"] != "delegation-ack" || m.Labels["delegation.source"] != itoa(source.ID) {
				continue
			}
			acks++
			if m.Author != "ana/commander" || m.Labels["delegation.delivery"] != itoa(res.Delegation.Delivery) || m.Labels["delegation.reply"] != itoa(reply.ID) || m.Labels["delegation.target"] != res.Delegation.Recipient || !strings.Contains(m.Text, "#"+itoa(reply.ID)) || !strings.Contains(m.Text, "Acknowledged") {
				t.Fatalf("ack = %+v", m)
			}
		}
		if acks != 1 {
			t.Fatalf("acks = %d, want 1", acks)
		}
		post(t, s, bus.PostInput{Channel: "m/dotfiles/typing-spinner", Re: res.Delegation.Delivery, Author: res.Delegation.Recipient, Text: "One more detail."})
		acks = 0
		for _, m := range ok(s.Read(ctx, bus.ReadFilter{Channel: chat, Limit: 1000})).get(t) {
			if m.Labels["kind"] == "delegation-ack" && m.Labels["delegation.source"] == itoa(source.ID) {
				acks++
			}
		}
		if acks != 1 {
			t.Fatalf("a second reply added an acknowledgment: %d", acks)
		}
	})

	t.Run("BlockedDelegationIsReportedOnce", func(t *testing.T) {
		blocker, hasBlocker := d.(bus.DelegationBlocker)
		if !hasBlocker {
			t.Fatal("store has no delegation blocker")
		}
		source := post(t, s, bus.PostInput{Channel: chat, Author: "ana", Text: "Ask the reboot captain for an update."})
		res := ok(d.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-typing-spinner", Source: source.ID, Channel: "m/dotfiles/typing-spinner", Mission: "dotfiles/typing-spinner"})).get(t)[0]
		reason := "its worktree /gone no longer exists (mission dotfiles/typing-spinner is succeeded)"
		first, dup, err := blocker.BlockDelegation(ctx, res.Delegation.Delivery, "srv717581", reason)
		noErr(t, err)
		if dup || first.Channel != chat || first.Author != "ana/commander" || first.Labels["kind"] != "delegation-blocked" || first.Labels["delegation.host"] != "srv717581" || first.Labels["delegation.target"] != res.Delegation.Recipient || !strings.Contains(first.Text, "@captain-typing-spinner") || !strings.Contains(first.Text, "srv717581") || !strings.Contains(first.Text, "/gone") {
			t.Fatalf("blocker = %+v duplicate=%v", first, dup)
		}
		if got := ok(d.DelegationByDelivery(ctx, res.Delegation.Delivery)).get(t); got.State != bus.DelegationBlocked {
			t.Fatalf("state = %q, want %q", got.State, bus.DelegationBlocked)
		}
		again, dup, err := blocker.BlockDelegation(ctx, res.Delegation.Delivery, "srv717581", "another reason")
		noErr(t, err)
		if !dup || again.ID != first.ID {
			t.Fatalf("second block = %+v duplicate=%v", again, dup)
		}
		count := 0
		for _, m := range ok(s.Read(ctx, bus.ReadFilter{Channel: chat, Limit: 1000})).get(t) {
			if m.Labels["kind"] == "delegation-blocked" && m.Labels["delegation.source"] == itoa(source.ID) {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("blocked messages = %d, want 1", count)
		}
	})
}

var OldDelegation = strings.ReplaceAll(`
INSERT INTO actors(id, name, first_seen, last_seen) VALUES ('ana', '', AT, AT), ('ana/commander', '', AT, AT), ('ana/captain-spinner', '', AT, AT), ('ana/captain-reboot', '', AT, AT);
INSERT INTO channels(path, created_by, created_at) VALUES ('commander', 'ana', AT), ('m/dotfiles/spinner', 'ana', AT);
INSERT INTO messages(channel, author, text, created_at) VALUES ('commander', 'ana', 'Fix the spinner.', AT);
INSERT INTO messages(channel, author, text, created_at) VALUES ('m/dotfiles/spinner', 'ana/commander', 'Request from the general', AT);
INSERT INTO messages(channel, author, text, created_at) VALUES ('commander', 'ana/commander', 'Delegated request', AT);
INSERT INTO delegations(sender, recipient, source, delivery, receipt, mission, channel, state, created_at)
VALUES ('ana/commander', 'ana/captain-spinner', 1, 2, 3, 'dotfiles/spinner', 'm/dotfiles/spinner', 'posted', AT);`, "AT", `'2026-01-01T00:00:00.000000000Z'`)

func RunOldDelegation(t *testing.T, s bus.Store, d bus.Delegator) {
	ctx := context.Background()
	in := bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-spinner", Source: 1, Channel: "m/dotfiles/spinner", Mission: "dotfiles/spinner"}
	other := in
	other.Recipient, other.Channel, other.Mission = "ana/captain-reboot", "m/dotfiles/reboot", "dotfiles/reboot"
	got := ok(d.Delegate(ctx, in, other)).get(t)
	if len(got) != 2 || got[0].Duplicate || !got[1].Duplicate || got[1].Delivery.ID != 2 || got[1].Receipt.ID != 3 {
		t.Fatalf("delegations = %+v", got)
	}
	post(t, s, bus.PostInput{Channel: "m/dotfiles/spinner", Re: 2, Author: "ana/captain-spinner", Text: "Fixed."})
	if old := ok(d.DelegationByDelivery(ctx, 2)).get(t); old.State != bus.DelegationAcknowledged {
		t.Fatalf("old delegation = %+v", old)
	}
}
