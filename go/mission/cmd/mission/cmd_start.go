package main

import (
	"cmp"
	"context"
	"strconv"

	"mission.local/prototype/internal/app/delegate"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func cmdStart(a Args, s *app) (any, error) {
	profile := busProfile(a)
	role, err := mission.RoleOf(profile)
	if err != nil {
		return nil, err
	}
	if role != mission.RoleCommander {
		return s.sorties().Start(a.At(1), profile)
	}
	raw := a.Get("source")
	if raw == "" {
		return nil, mission.Problem("usage", "the commander needs the general's request: mission --as commander start REPO/SLUG --source MESSAGE")
	}
	source, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || source <= 0 {
		return nil, mission.Problem("usage", "--source must be a message id")
	}
	sender, err := ledger.Actor(profile)
	if err != nil {
		return nil, err
	}
	store, err := s.Bus()
	if err != nil {
		return nil, err
	}
	in := delegate.StartInput{Sender: sender, Source: source, Mission: cmp.Or(a.Get("mission"), a.Get("ticket"), a.At(1))}
	return (&delegate.CommanderStarter{Ledger: s.ledger(), Store: store, Sorties: s.sorties()}).Start(context.Background(), in)
}
