package pgbus

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	pollTimeout   = 10 * time.Second
	outageAllowed = 20 * time.Second
)

var errClosed = errors.New("postgres bus: closed")

type cursors struct{ head, rev int64 }

type feed struct {
	mu       sync.Mutex
	waiters  int
	polling  bool
	next     chan struct{}
	at       cursors
	err      error
	failing  time.Time
	closed   chan struct{}
	shutdown sync.Once
}

func newFeed() *feed { return &feed{next: make(chan struct{}), closed: make(chan struct{})} }

func (f *feed) close() { f.shutdown.Do(func() { close(f.closed) }) }

func (f *feed) publish(at cursors, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case err == nil:
		f.at, f.err, f.failing = at, nil, time.Time{}
	case f.err == nil:
		f.failing = time.Now()
		fallthrough
	default:
		f.err = err
	}
	close(f.next)
	f.next = make(chan struct{})
}

func (s *Store) poller(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), pollTimeout)
		at, err := s.cursors(ctx)
		cancel()
		s.feed.publish(at, err)
		select {
		case <-s.feed.closed:
			return
		case <-t.C:
		}
		s.feed.mu.Lock()
		if s.feed.waiters == 0 {
			s.feed.polling = false
			s.feed.mu.Unlock()
			return
		}
		s.feed.mu.Unlock()
	}
}

func (s *Store) cursors(ctx context.Context) (cursors, error) {
	var at cursors
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT COALESCE(MAX(id), 0) FROM messages), (SELECT COALESCE(MAX(seq), 0) FROM changes)`).Scan(&at.head, &at.rev)
	return at, err
}

func (s *Store) waitFor(ctx context.Context, after int64, pick func(cursors) int64) (int64, error) {
	if at, err := s.cursors(ctx); err == nil && pick(at) > after {
		return pick(at), nil
	}
	f := s.feed
	f.mu.Lock()
	f.waiters++
	if !f.polling {
		f.polling, f.err, f.failing = true, nil, time.Time{}
		go s.poller(s.poll)
	}
	next := f.next
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.waiters--
		f.mu.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-f.closed:
			return 0, errClosed
		case <-next:
		}
		f.mu.Lock()
		at, err, failing := f.at, f.err, f.failing
		next = f.next
		f.mu.Unlock()
		if err == nil && pick(at) > after {
			return pick(at), nil
		}
		if err != nil && time.Since(failing) > s.outage {
			return 0, err
		}
	}
}
