package dispatch

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

type flakyBus struct {
	*sqlitebus.Store
	mu   sync.Mutex
	left map[string]int
}

func (b *flakyBus) drop(call string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.left[call] == 0 {
		return nil
	}
	b.left[call]--
	return errors.New("connection reset by peer")
}

func (b *flakyBus) Rev(ctx context.Context) (int64, error) {
	if err := b.drop("rev"); err != nil {
		return 0, err
	}
	return b.Store.Rev(ctx)
}

func (b *flakyBus) Read(ctx context.Context, f bus.ReadFilter) ([]bus.Message, error) {
	if err := b.drop("read"); err != nil {
		return nil, err
	}
	return b.Store.Read(ctx, f)
}

func (b *flakyBus) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	if err := b.drop("post"); err != nil {
		return bus.PostResult{}, err
	}
	return b.Store.Post(ctx, in)
}

func (b *flakyBus) EndDispatch(ctx context.Context, id int64, state, reason string) error {
	if err := b.drop("end"); err != nil {
		return err
	}
	return b.Store.EndDispatch(ctx, id, state, reason)
}

func TestATurnSurvivesADatabaseThatDropsConnections(t *testing.T) {
	f := newDispatchFixture(t, "trooper-demo-1")
	root := f.say("general", "@trooper-demo-1 ping")
	flaky := &flakyBus{Store: f.store, left: map[string]int{"rev": 2, "read": 1, "post": 2, "end": 2}}
	d := New(flaky, f.cfg, fakeHarnesses, osproc.Starter{}, io.Discard)
	d.pause = 5 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- d.Run(ctx, false) }()
	for {
		jobs, err := f.store.DispatchJobs(ctx)
		must(t, err)
		if len(jobs) == 1 && jobs[0].State == "done" {
			break
		}
		select {
		case err := <-ended:
			t.Fatalf("the dispatcher stopped: %v; jobs %+v", err, jobs)
		case <-time.After(20 * time.Millisecond):
		}
	}
	if replies, runs := f.replies(root.ID), f.runs(); len(replies) != 1 || len(runs) != 1 {
		t.Fatalf("%d replies from %d paid turns", len(replies), len(runs))
	}
}
