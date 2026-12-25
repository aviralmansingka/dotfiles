package httpbus

import (
	"context"
	"slices"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

var _ bus.DispatchQueue = (*Client)(nil)

type dispatchArgs struct {
	ID     int64         `json:"id"`
	Lease  time.Duration `json:"lease,omitempty"`
	State  string        `json:"state,omitempty"`
	At     time.Time     `json:"at"`
	Reason string        `json:"reason,omitempty"`
}

type dispatchThread struct {
	Actor  string `json:"actor"`
	Thread int64  `json:"thread"`
}

func ownJobs(p string, jobs []bus.DispatchJob) []bus.DispatchJob {
	return slices.DeleteFunc(jobs, func(j bus.DispatchJob) bool { return !Allowed(p, j.Actor) })
}

func (h *Handler) onJob(ctx context.Context, p string, id int64, do func() error) error {
	open, err := h.Backend.OpenDispatch(ctx)
	if err != nil {
		return err
	}
	for _, j := range open {
		if j.ID == id {
			if err := as(p, j.Actor); err != nil {
				return err
			}
			return do()
		}
	}
	return nil
}

func dispatchMethods() map[string]method {
	return map[string]method{
		"dispatch_floor": call(false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) {
			return h.Backend.DispatchFloor(ctx)
		}),
		"dispatch_queue": call(false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) {
			floor, err := h.Backend.DispatchFloor(ctx)
			if err != nil {
				return nil, err
			}
			return h.Backend.QueueDispatch(ctx, floor)
		}),
		"dispatch_open": call(false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) {
			jobs, err := h.Backend.OpenDispatch(ctx)
			return ownJobs(p, jobs), err
		}),
		"dispatch_jobs": call(false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) {
			jobs, err := h.Backend.DispatchJobs(ctx)
			return ownJobs(p, jobs), err
		}),
		"dispatch_take": call(false, func(ctx context.Context, h *Handler, p string, a dispatchArgs) (any, error) {
			taken := false
			err := h.onJob(ctx, p, a.ID, func() (err error) {
				taken, err = h.Backend.TakeDispatch(ctx, a.ID, a.Lease)
				return err
			})
			return taken, err
		}),
		"dispatch_renew": call(false, func(ctx context.Context, h *Handler, p string, a dispatchArgs) (any, error) {
			return nil, h.onJob(ctx, p, a.ID, func() error { return h.Backend.RenewDispatch(ctx, a.ID, a.Lease) })
		}),
		"dispatch_end": call(false, func(ctx context.Context, h *Handler, p string, a dispatchArgs) (any, error) {
			return nil, h.onJob(ctx, p, a.ID, func() error { return h.Backend.EndDispatch(ctx, a.ID, a.State, a.Reason) })
		}),
		"dispatch_retry": call(false, func(ctx context.Context, h *Handler, p string, a dispatchArgs) (any, error) {
			return nil, h.onJob(ctx, p, a.ID, func() error { return h.Backend.RetryDispatch(ctx, a.ID, a.At, a.Reason) })
		}),
		"dispatch_session": call(false, func(ctx context.Context, h *Handler, p string, a dispatchThread) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.DispatchSession(ctx, a.Actor, a.Thread)
		}),
		"set_dispatch_session": call(false, func(ctx context.Context, h *Handler, p string, d bus.DispatchSession) (any, error) {
			if err := as(p, d.Actor); err != nil {
				return nil, err
			}
			return nil, h.Backend.SetDispatchSession(ctx, d)
		}),
	}
}

func (c *Client) DispatchFloor(ctx context.Context) (int64, error) {
	return get[int64](c, ctx, "dispatch_floor", struct{}{})
}

func (c *Client) QueueDispatch(ctx context.Context, _ int64) (int, error) {
	return get[int](c, ctx, "dispatch_queue", struct{}{})
}

func (c *Client) OpenDispatch(ctx context.Context) ([]bus.DispatchJob, error) {
	return get[[]bus.DispatchJob](c, ctx, "dispatch_open", struct{}{})
}

func (c *Client) DispatchJobs(ctx context.Context) ([]bus.DispatchJob, error) {
	return get[[]bus.DispatchJob](c, ctx, "dispatch_jobs", struct{}{})
}

func (c *Client) TakeDispatch(ctx context.Context, id int64, lease time.Duration) (bool, error) {
	return get[bool](c, ctx, "dispatch_take", dispatchArgs{ID: id, Lease: lease})
}

func (c *Client) RenewDispatch(ctx context.Context, id int64, lease time.Duration) error {
	return c.call(ctx, "dispatch_renew", dispatchArgs{ID: id, Lease: lease}, nil)
}

func (c *Client) EndDispatch(ctx context.Context, id int64, state, reason string) error {
	return c.call(ctx, "dispatch_end", dispatchArgs{ID: id, State: state, Reason: reason}, nil)
}

func (c *Client) RetryDispatch(ctx context.Context, id int64, at time.Time, reason string) error {
	return c.call(ctx, "dispatch_retry", dispatchArgs{ID: id, At: at, Reason: reason}, nil)
}

func (c *Client) DispatchSession(ctx context.Context, actor string, thread int64) (bus.DispatchSession, error) {
	return get[bus.DispatchSession](c, ctx, "dispatch_session", dispatchThread{Actor: actor, Thread: thread})
}

func (c *Client) SetDispatchSession(ctx context.Context, d bus.DispatchSession) error {
	return c.call(ctx, "set_dispatch_session", d, nil)
}
