package bus

import (
	"context"
	"errors"
	"time"

	"mission.local/prototype/internal/platform"
)

func WaitInbox(ctx context.Context, s Store, q InboxQuery) ([]InboxEntry, error) {
	for {
		head, err := s.Head(ctx)
		if err != nil {
			return nil, err
		}
		entries, err := s.Inbox(ctx, q)
		if err != nil || len(entries) > 0 {
			return entries, err
		}
		due, err := nextSnoozeDue(ctx, s, q)
		if err != nil {
			return nil, err
		}
		waitCtx, cancel := ctx, context.CancelFunc(func() {})
		if !due.IsZero() {
			waitCtx, cancel = context.WithTimeout(ctx, max(due.Sub(platform.Now()), 0))
		}
		_, err = WaitSending(waitCtx, s, head, s.Wait)
		cancel()
		if err != nil && (ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded)) {
			return nil, err
		}
	}
}

func nextSnoozeDue(ctx context.Context, s Store, q InboxQuery) (time.Time, error) {
	if q.Snoozed || q.Done {
		return time.Time{}, nil
	}
	q.Snoozed, q.UnreadOnly, q.Limit = true, false, 0
	snoozed, err := s.Inbox(ctx, q)
	var due time.Time
	for _, e := range snoozed {
		if e.Snoozed != nil && (due.IsZero() || e.Snoozed.Before(due)) {
			due = *e.Snoozed
		}
	}
	return due, err
}
