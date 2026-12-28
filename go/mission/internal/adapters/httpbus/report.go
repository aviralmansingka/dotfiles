package httpbus

import (
	"context"
	"fmt"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

var _ bus.Reporter = (*Client)(nil)

type reportArgs struct {
	Commander string    `json:"commander"`
	ID        int64     `json:"id"`
	Until     time.Time `json:"until"`
	Text      string    `json:"text,omitempty"`
}

func reporting(do func(ctx context.Context, r bus.Reporter, a reportArgs) (any, error)) method {
	return call(false, func(ctx context.Context, h *Handler, p string, a reportArgs) (any, error) {
		if err := as(p, a.Commander); err != nil {
			return nil, err
		}
		r, err := h.reporter()
		if err != nil {
			return nil, err
		}
		return do(ctx, r, a)
	})
}

func (h *Handler) reporter() (bus.Reporter, error) {
	r, ok := h.Backend.(bus.Reporter)
	if !ok {
		return nil, fmt.Errorf("%w: this bus cannot record a report", bus.ErrInvalid)
	}
	return r, nil
}

func reportMethods() map[string]method {
	return map[string]method{
		"queue_report": call(false, func(ctx context.Context, h *Handler, p string, in bus.ReportInput) (any, error) {
			if err := as(p, in.Sender); err != nil {
				return nil, err
			}
			r, err := h.reporter()
			if err != nil {
				return nil, err
			}
			return r.QueueReport(ctx, in)
		}),
		"open_report": reporting(func(ctx context.Context, r bus.Reporter, a reportArgs) (any, error) {
			return r.OpenReport(ctx, a.Commander, a.ID)
		}),
		"hand_report": reporting(func(ctx context.Context, r bus.Reporter, a reportArgs) (any, error) {
			return nil, r.HandReport(ctx, a.Commander, a.ID, a.Until)
		}),
		"file_report": reporting(func(ctx context.Context, r bus.Reporter, a reportArgs) (any, error) {
			return r.FileReport(ctx, a.Commander, a.ID, a.Text)
		}),
	}
}

func (c *Client) QueueReport(ctx context.Context, in bus.ReportInput) (bool, error) {
	return get[bool](c, ctx, "queue_report", in)
}

func (c *Client) OpenReport(ctx context.Context, commander string, id int64) (bus.Report, error) {
	return get[bus.Report](c, ctx, "open_report", reportArgs{Commander: commander, ID: id})
}

func (c *Client) HandReport(ctx context.Context, commander string, id int64, until time.Time) error {
	return c.call(ctx, "hand_report", reportArgs{Commander: commander, ID: id, Until: until}, nil)
}

func (c *Client) FileReport(ctx context.Context, commander string, id int64, text string) (bus.PostResult, error) {
	return get[bus.PostResult](c, ctx, "file_report", reportArgs{Commander: commander, ID: id, Text: text})
}
