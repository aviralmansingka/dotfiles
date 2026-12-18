package main

import (
	"context"
	"time"

	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

// missionBus is every bus feature the CLI uses. MISSION_BUS picks the
// adapter: https:// is a remote bus, postgres:// a database, else a file.
type missionBus interface {
	httpbus.Backend
	bus.Blobs
}

// dispatchBus adds the job queue, which only a direct store keeps.
type dispatchBus interface {
	missionBus
	DispatchFloor(ctx context.Context) (int64, error)
	QueueDispatch(ctx context.Context, floor int64) (int, error)
	ClaimDispatch(ctx context.Context, limit int, lease time.Duration) ([]bus.DispatchJob, error)
	RenewDispatch(ctx context.Context, id int64, lease time.Duration) error
	EndDispatch(ctx context.Context, id int64, state, reason string) error
	RetryDispatch(ctx context.Context, id int64, at time.Time, reason string) error
	DispatchJobs(ctx context.Context) ([]bus.DispatchJob, error)
	DispatchOpen(ctx context.Context) (int, error)
	DispatchQueued(ctx context.Context) (int, error)
	DispatchSession(ctx context.Context, actor string, thread int64) (bus.DispatchSession, error)
	SetDispatchSession(ctx context.Context, d bus.DispatchSession) error
}

var (
	_ dispatchBus = (*sqlitebus.Store)(nil)
	_ dispatchBus = (*pgbus.Store)(nil)
	_ missionBus  = (*httpbus.Client)(nil)
)

func openBus(ctx context.Context) (missionBus, error) {
	loc, err := sqlitebus.DefaultPath()
	if err != nil {
		return nil, err
	}
	switch {
	case httpbus.IsURL(loc):
		return httpbus.Dial(loc)
	case pgbus.IsURL(loc):
		return pgbus.Open(ctx, loc)
	}
	return sqlitebus.Open(ctx, loc)
}

// openDirectBus is a store this process owns: dispatch and serve need one.
func openDirectBus(ctx context.Context, verb string) (dispatchBus, error) {
	s, err := openBus(ctx)
	if err != nil {
		return nil, err
	}
	d, ok := s.(dispatchBus)
	if !ok {
		s.Close()
		return nil, mission.Problem("usage", "%s needs a direct bus: set MISSION_BUS to a file path or a postgres:// URL, not a remote https:// bus", verb)
	}
	return d, nil
}
