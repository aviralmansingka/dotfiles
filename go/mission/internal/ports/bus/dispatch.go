package bus

import (
	"context"
	"time"
)

type DispatchJob struct {
	ID      int64  `json:"id"`
	Actor   string `json:"actor"`
	Thread  int64  `json:"thread"`
	Message int64  `json:"message"`
	State   string `json:"state"`
	Tries   int    `json:"tries"`
	Error   string `json:"error,omitempty"`
}

type DispatchSession struct {
	Actor       string `json:"actor"`
	Thread      int64  `json:"thread"`
	Harness     string `json:"harness"`
	Session     string `json:"session"`
	LastMessage int64  `json:"last_message"`
	State       string `json:"state,omitempty"`
}

type DispatchScope func(actor string) bool

func (s DispatchScope) Claims(actor string) bool { return s == nil || s(actor) }

type DispatchQueue interface {
	DispatchFloor(ctx context.Context) (int64, error)
	QueueDispatch(ctx context.Context, floor int64) (int, error)
	ClaimDispatch(ctx context.Context, limit int, lease time.Duration, scope DispatchScope) ([]DispatchJob, error)
	RenewDispatch(ctx context.Context, id int64, lease time.Duration) error
	EndDispatch(ctx context.Context, id int64, state, reason string) error
	RetryDispatch(ctx context.Context, id int64, at time.Time, reason string) error
	DispatchJobs(ctx context.Context) ([]DispatchJob, error)
	DispatchOpen(ctx context.Context, scope DispatchScope) (int, error)
	DispatchQueued(ctx context.Context, scope DispatchScope) (int, error)
	DispatchSession(ctx context.Context, actor string, thread int64) (DispatchSession, error)
	SetDispatchSession(ctx context.Context, d DispatchSession) error
}
