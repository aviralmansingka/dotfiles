package main

import (
	"cmp"
	"context"
	"strconv"

	"mission.local/prototype/internal/app/delegate"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func cmdDelegate(a Args, s *app) (any, error) {
	raw := a.Get("source")
	if raw == "" {
		return nil, mission.Problem("usage", "delegate needs the general's request: mission delegate --source MESSAGE [--to CLONE | --mission REPO/SLUG | --pr REF]")
	}
	source, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || source <= 0 {
		return nil, mission.Problem("usage", "--source must be a message id")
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
		Source:  source,
		To:      cmp.Or(a.Get("to"), a.Get("target")),
		Mission: cmp.Or(a.Get("mission"), a.Get("handle")),
		PR:      a.Get("pr"),
		Text:    a.Get("text"),
	}
	return (&delegate.Delegator{Ledger: s.ledger(), Store: store, Delegations: delegator}).Delegate(context.Background(), in)
}
