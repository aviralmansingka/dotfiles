package board

import (
	"context"
	"maps"
	"sync"
	"time"
)

type watchState struct {
	mu       sync.Mutex
	version  int64
	journals map[string]int64
	beats    map[string]string
}

func (s *Source) poll(ctx context.Context) (int64, error) {
	w := &s.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	journals, err := s.Vault.JournalSizes()
	if err != nil {
		return 0, err
	}
	beats, err := s.Bus.Heartbeats(ctx)
	if err != nil {
		return 0, err
	}
	if w.version == 0 || !maps.Equal(journals, w.journals) || !maps.Equal(beats, w.beats) {
		w.journals, w.beats = journals, beats
		w.version++
	}
	return w.version, nil
}

func (s *Source) Wait(ctx context.Context, after int64) (int64, error) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		version, err := s.poll(ctx)
		if err != nil || version > after {
			return version, err
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-tick.C:
		}
	}
}
