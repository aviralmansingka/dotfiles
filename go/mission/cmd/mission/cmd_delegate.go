package main

import (
	"context"

	"mission.local/prototype/internal/app/delegate"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func cmdDelegate(a Args, s *app) (any, error) {
	source, err := messageIDs(a.Flags["source"])
	if err != nil {
		return nil, err
	}
	if len(source) != 1 {
		return nil, mission.Problem("usage", "delegate needs the general's request: mission delegate --source MESSAGE [--to CLONE]... [--mission REPO/SLUG]... [--pr REF] [--running [--project NAME]]")
	}
	sender, err := ledger.Actor(busProfile(a))
	if err != nil {
		return nil, err
	}
	store, err := s.Bus()
	if err != nil {
		return nil, err
	}
	delegator, ok := store.(bus.Delegator)
	if !ok {
		return nil, mission.Problem("usage", "this bus cannot record a delegation")
	}
	in := delegate.DelegateInput{
		Sender:  sender,
		Source:  source[0],
		To:      append(a.Flags["to"], a.Flags["target"]...),
		Mission: append(a.Flags["mission"], a.Flags["handle"]...),
		PR:      a.Get("pr"),
		Text:    a.Get("text"),
		Running: a.Has("running"),
		Project: a.Get("project"),
	}
	return (&delegate.Delegator{Ledger: s.ledger(), Store: store, Delegations: delegator, Projects: s.projects}).Delegate(context.Background(), in)
}
