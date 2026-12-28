package main

import (
	"context"
	"strings"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func cmdReport(a Args, s *app) (any, error) {
	id, err := positiveID(a.At(1), "report id")
	if err != nil || len(a.Pos) != 2 || strings.TrimSpace(a.Get("text")) == "" {
		return nil, mission.Problem("usage", "report needs the id mission dispatch gave you and your text: mission --as commander report ID --text TEXT")
	}
	commander, err := ledger.Actor(busProfile(a))
	if err != nil {
		return nil, err
	}
	store, err := s.Bus()
	if err != nil {
		return nil, err
	}
	reports, ok := store.(bus.Reporter)
	if !ok {
		return nil, mission.Problem("usage", "this bus cannot file a report")
	}
	posted, err := reports.FileReport(context.Background(), commander, id, a.Get("text"))
	if err != nil {
		return nil, ledger.BusError(err)
	}
	return posted, nil
}
