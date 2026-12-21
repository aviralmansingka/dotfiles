package holotable

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
)

type brokenTasks struct{ broken *atomic.Bool }

func (b brokenTasks) List(context.Context, TaskFilter) ([]Task, error) {
	if b.broken.Load() {
		return nil, errors.New("mission busy-vault: edit_pending")
	}
	return nil, nil
}

func (brokenTasks) Get(context.Context, string) (Task, []TaskEvent, error) {
	return Task{}, nil, errors.New("mission busy-vault: edit_pending")
}

func (brokenTasks) Wait(ctx context.Context, _ int64) (int64, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

func TestTasksHeaderTellsTheSourceApart(t *testing.T) {
	t.Parallel()
	broke := &atomic.Bool{}
	screen := func(opts ...Option) string {
		broke.Store(false)
		m := open(t, tempStore(t), DemoUser, 120, 30, opts...)
		broke.Store(true)
		press(m, "gt")
		return strings.Join(plain(m), "\n")
	}
	working := &DemoTasks{events: map[string][]TaskEvent{}, version: 1, changed: make(chan struct{})}
	live := screen(WithTasks(working))
	if !strings.Contains(live, "● live") || strings.Contains(live, "reconnecting") {
		t.Fatalf("a working source is live:\n%s", live)
	}
	broken := screen(WithTasks(brokenTasks{broke}))
	if !strings.Contains(broken, "● reconnecting") || strings.Contains(broken, "● live") {
		t.Fatalf("a failing source reconnects:\n%s", broken)
	}
	if !strings.Contains(broken, "edit_pending") {
		t.Fatalf("a failing source shows its error:\n%s", broken)
	}
	none := screen(WithoutTasks("no missions ledger on this machine"))
	if strings.Contains(none, "●") || strings.Contains(none, "reconnecting") || strings.Contains(none, "--demo") {
		t.Fatalf("no ledger shows no live dot:\n%s", none)
	}
	if !strings.Contains(none, "no missions ledger on this machine") {
		t.Fatalf("no ledger says so:\n%s", none)
	}
	bare := screen()
	if strings.Contains(bare, "●") || strings.Contains(bare, "--demo") {
		t.Fatalf("no source shows no live dot:\n%s", bare)
	}
}
