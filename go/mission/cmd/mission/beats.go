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
	once  sync.Once
	store *sqlitebus.Store
	err   error
}

func (b *busBeats) open() (*sqlitebus.Store, error) {
	b.once.Do(func() { b.store, b.err = sqlitebus.OpenDefault(context.Background()) })
	return b.store, b.err
}

func (b *busBeats) bus(context.Context) (bus.Store, error) {
	st, e := b.open()
	if e != nil {
		return nil, e
	}
	return st, nil
}

func (b *busBeats) Beat(run string, at time.Time) error {
	st, e := b.open()
	if e != nil {
		return e
	}
	return st.Beat(context.Background(), run, at)
}

func (b *busBeats) LastBeat(run string) (time.Time, bool, error) {
	st, e := b.open()
	if e != nil {
		return time.Time{}, false, e
	}
	return st.LastBeat(context.Background(), run)
}
