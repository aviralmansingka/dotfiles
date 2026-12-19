package wake

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/clock"
)

func SendDueEvery(ctx context.Context, s bus.Store, every time.Duration, w *Waker) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := s.SendDue(ctx, clock.Now()); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "mission serve: schedules:", err)
		} else if n > 0 {
			w.Wake("")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Waker runs a wake hook after writes. A wake during a run queues one more
// run; "person" outranks "agent" because only a person's post can need dispatch.
type Waker struct {
	Run     func(kind string) ([]byte, error)
	mu      sync.Mutex
	running bool
	pending string
}

func (w *Waker) Wake(actor string) {
	if w.Run == nil {
		return
	}
	kind := "person"
	if bus.IsAgent(actor) {
		kind = "agent"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running {
		if w.pending != "person" {
			w.pending = kind
		}
		return
	}
	w.running = true
	go w.run(kind)
}

func (w *Waker) run(kind string) {
	for {
		out, err := w.Run(kind)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mission serve: MISSION_WAKE: %v: %s\n", err, out)
		}
		w.mu.Lock()
		kind, w.pending = w.pending, ""
		if kind == "" {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
	}
}
