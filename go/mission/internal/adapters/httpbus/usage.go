package httpbus

import (
	"context"

	"mission.local/prototype/internal/ports/usage"
)

var _ usage.Store = (*Client)(nil)

type usageRecordArgs struct {
	Turns []usage.Turn `json:"turns"`
}

func usageMethods() map[string]method {
	return map[string]method{
		"usage_record": call(false, false, func(ctx context.Context, h *Handler, p string, a usageRecordArgs) (any, error) {
			for _, t := range a.Turns {
				if err := as(p, t.Actor); err != nil {
					return nil, err
				}
			}
			return nil, h.Backend.RecordUsage(ctx, a.Turns)
		}),
		"usage_list": call(false, false, func(ctx context.Context, h *Handler, p string, f usage.Filter) (any, error) {
			return h.Backend.Usage(ctx, f)
		}),
	}
}

func (c *Client) RecordUsage(ctx context.Context, turns []usage.Turn) error {
	return c.call(ctx, "usage_record", usageRecordArgs{Turns: turns}, nil)
}

func (c *Client) Usage(ctx context.Context, f usage.Filter) ([]usage.Turn, error) {
	return get[[]usage.Turn](c, ctx, "usage_list", f)
}
