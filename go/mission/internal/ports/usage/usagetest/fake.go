package usagetest

import (
	"context"
	"sync"

	"mission.local/prototype/internal/ports/usage"
)

type Fake struct {
	mu    sync.Mutex
	turns map[string]usage.Turn
}

func NewFake() *Fake { return &Fake{turns: map[string]usage.Turn{}} }

func (f *Fake) RecordUsage(_ context.Context, turns []usage.Turn) error {
	if err := usage.Check(turns); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range turns {
		f.turns[t.Key] = t
	}
	return nil
}

func (f *Fake) Usage(_ context.Context, filter usage.Filter) ([]usage.Turn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all := make([]usage.Turn, 0, len(f.turns))
	for _, t := range f.turns {
		all = append(all, t)
	}
	return usage.Apply(filter, all), nil
}
