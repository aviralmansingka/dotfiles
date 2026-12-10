package main

import (
	"context"
	"sync"
	"time"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

type Heartbeats interface {
	Beat(run string, at time.Time) error
	LastBeat(run string) (time.Time, bool, error)
}

type busBeats struct {
	mu    sync.Mutex
	store *sqlitebus.Store
}

func (b *busBeats) open(ctx context.Context) (*sqlitebus.Store, error) {
	b.mu.Lock()
	st := b.store
	b.mu.Unlock()
	if st != nil {
		return st, nil
	}
	st, e := sqlitebus.OpenDefault(ctx)
	if e != nil {
		return nil, e
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.store != nil {
		_ = st.Close()
		return b.store, nil
	}
	b.store = st
	return st, nil
}

func (b *busBeats) bus(ctx context.Context) (bus.Store, error) {
	st, e := b.open(ctx)
	if e != nil {
		return nil, e
	}
	return st, nil
}

func (b *busBeats) Beat(run string, at time.Time) error {
	st, e := b.open(context.Background())
	if e != nil {
		return e
	}
	return st.Beat(context.Background(), run, at)
}

func (b *busBeats) LastBeat(run string) (time.Time, bool, error) {
	st, e := b.open(context.Background())
	if e != nil {
		return time.Time{}, false, e
	}
	return st.LastBeat(context.Background(), run)
}
