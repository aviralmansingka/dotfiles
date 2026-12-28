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
	Channel string `json:"channel,omitempty"`
	Ready   bool   `json:"ready,omitempty"`
	State   string `json:"state"`
	Tries   int    `json:"tries"`
	Note    string `json:"note,omitempty"`
	Report  int64  `json:"report,omitempty"`
}

type DispatchSession struct {
	Actor       string `json:"actor"`
	Thread      int64  `json:"thread"`
	Harness     string `json:"harness"`
	Session     string `json:"session"`
	LastMessage int64  `json:"last_message"`
	State       string `json:"state,omitempty"`
}

type DispatchScope func(j DispatchJob) bool

func (s DispatchScope) Claims(j DispatchJob) bool { return s == nil || s(j) }

func ClaimDispatch(ctx context.Context, q DispatchQueue, limit int, lease time.Duration, scope DispatchScope) ([]DispatchJob, error) {
	if limit <= 0 {
		return nil, nil
	}
	open, err := q.OpenDispatch(ctx)
	if err != nil {
		return nil, err
	}
	var jobs []DispatchJob
	for _, j := range open {
		if len(jobs) == limit {
			break
		}
		if !j.Ready || !scope.Claims(j) {
			continue
		}
		taken, err := q.TakeDispatch(ctx, j.ID, lease)
		if err != nil {
			if len(jobs) > 0 {
				return jobs, nil
			}
			return nil, err
		}
		if taken {
			j.State, j.Ready = "running", false
			j.Tries++
			jobs = append(jobs, j)
		}
	}
	return jobs, nil
}

func CountDispatch(ctx context.Context, q DispatchQueue, scope DispatchScope) (int, error) {
	open, err := q.OpenDispatch(ctx)
	n := 0
	for _, j := range open {
		if scope.Claims(j) {
			n++
		}
	}
	return n, err
}

type DispatchQueue interface {
	DispatchFloor(ctx context.Context) (int64, error)
	QueueDispatch(ctx context.Context, floor int64) (int, error)
	OpenDispatch(ctx context.Context) ([]DispatchJob, error)
	TakeDispatch(ctx context.Context, id int64, lease time.Duration) (bool, error)
	RenewDispatch(ctx context.Context, id int64, lease time.Duration) error
	EndDispatch(ctx context.Context, id int64, state, reason string) error
	RetryDispatch(ctx context.Context, id int64, at time.Time, reason string) error
	DispatchJobs(ctx context.Context) ([]DispatchJob, error)
	DispatchSession(ctx context.Context, actor string, thread int64) (DispatchSession, error)
	SetDispatchSession(ctx context.Context, d DispatchSession) error
}
