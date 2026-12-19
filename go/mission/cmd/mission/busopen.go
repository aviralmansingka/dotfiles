package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/blob"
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

func busLocation() (string, error) {
	if loc := os.Getenv("MISSION_BUS"); loc != "" {
		return loc, nil
	}
	if loc, err := httpbus.RemoteEnv("MISSION_BUS"); err != nil || loc != "" {
		return loc, err
	}
	return sqlitebus.DefaultPath()
}

func openBus(ctx context.Context) (missionBus, error) {
	loc, err := busLocation()
	if err != nil {
		return nil, err
	}
	switch {
	case httpbus.IsURL(loc):
		return httpbus.Dial(loc, blobstore.Dir(blobstore.CacheDir()))
	case pgbus.IsURL(loc):
		return openPostgres(ctx, loc)
	}
	return openSQLite(ctx, loc)
}

func openSQLite(ctx context.Context, path string) (*sqlitebus.Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return sqlitebus.Open(ctx, path, blobstore.Dir(abs+".files"))
}

func openPostgres(ctx context.Context, dsn string) (*pgbus.Store, error) {
	r2, err := blobstore.R2FromEnv()
	if err != nil {
		return nil, err
	}
	var bucket blob.Bucket
	if r2 != nil {
		bucket = r2
	}
	return pgbus.Open(ctx, dsn, blobstore.Dir(blobstore.CacheDir()), bucket)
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
