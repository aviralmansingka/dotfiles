package main

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func TestDelegateAcknowledgmentLeavesCompletedMissionUnchanged(t *testing.T) {
	d := newDelegateDesk(t)
	m := mission.Mission{Repo: "dotfiles", Slug: "typing-spinner", Title: "Fix the spinner", Goal: "Keep the turn closed", Kind: "implementation",
		Steps:       []mission.Step{{Title: "Do the work", Output: "step-01.md"}},
		Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Merge?"}}}
	r, err := d.s.ledger().Create(m)
	must(t, err)
	_, err = d.s.Store.Update(r.Handle, "test", func(rec *mission.Record) error {
		rec.State.Status = mission.StatusSucceeded
		rec.State.Current = "S01"
		rec.State.Steps["S01"] = mission.StepState{Status: mission.StepPassed, Attempts: 1, Attempt: "run-1"}
		rec.State.PullRequest = &mission.PullRequest{Number: 1116, URL: "https://github.com/ana/dotfiles/pull/1116"}
		rec.State.Attempts = []mission.Attempt{{ID: "run-1", Step: "S01", Agent: "trooper-typing-spinner-1", Status: mission.AttemptSucceeded}}
		return nil
	})
	must(t, err)
	before, err := d.s.ledger().Load(r.Handle)
	must(t, err)
	permissions := map[mission.Action][]mission.Role{}
	for actor, roles := range mission.Permissions {
		permissions[actor] = append([]mission.Role(nil), roles...)
	}
	source := d.post("ana", bus.CommanderChannel, "Fix PR #1116.", nil)
	res, code := d.delegate(source.ID, "--pr", "#1116")
	if code != 0 || res.Data.Target != "captain-typing-spinner" || res.Data.State != bus.DelegationPosted {
		t.Fatalf("delegation = %+v exit=%d", res, code)
	}
	ctx := context.Background()
	reply, err := d.store().Post(ctx, bus.PostInput{Channel: "m/dotfiles/typing-spinner", Re: res.Data.Delivery, Author: "ana/captain-typing-spinner", Text: "PR #1116 is fixed."})
	must(t, err)
	var acks []bus.Message
	for _, msg := range d.read(bus.CommanderChannel) {
		if msg.Labels["kind"] == "delegation-ack" && msg.Labels["delegation.source"] == strconv.FormatInt(source.ID, 10) {
			acks = append(acks, msg)
		}
	}
	if len(acks) != 1 || acks[0].Author != "ana/commander" || acks[0].Labels["delegation.reply"] != strconv.FormatInt(reply.Message.ID, 10) || acks[0].Labels["delegation.delivery"] != strconv.FormatInt(res.Data.Delivery, 10) || !strings.Contains(acks[0].Text, "#"+strconv.FormatInt(reply.Message.ID, 10)) {
		t.Fatalf("acks = %+v", acks)
	}
	del, err := d.store().(bus.Delegator).DelegationByDelivery(ctx, res.Data.Delivery)
	must(t, err)
	if del.State != bus.DelegationAcknowledged {
		t.Fatalf("state = %q", del.State)
	}
	after, err := d.s.ledger().Load(r.Handle)
	must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("the delegation changed the completed mission:\nbefore=%+v\nafter=%+v", before, after)
	}
	if !reflect.DeepEqual(permissions, mission.Permissions) {
		t.Fatalf("checkpoint permissions changed: %+v -> %+v", permissions, mission.Permissions)
	}
}
