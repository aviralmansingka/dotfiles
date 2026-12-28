package httpbus

import (
	"context"
	"fmt"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

var _ bus.Memory = (*Client)(nil)

func memoryMethods() map[string]method {
	return map[string]method{
		"remember": call(false, func(ctx context.Context, h *Handler, p string, in bus.NoteInput) (any, error) {
			if err := as(p, in.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Remember(ctx, in)
		}),
		"forget": call(false, func(ctx context.Context, h *Handler, p string, in bus.ForgetInput) (any, error) {
			if err := as(p, in.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Forget(ctx, in)
		}),
		"notes": call(false, func(ctx context.Context, h *Handler, p string, f bus.NoteFilter) (any, error) {
			if user, _, _ := strings.Cut(p, "/"); p != Admin && user != f.Owner {
				return nil, fmt.Errorf("%w: this token may not read the notes of %s", bus.ErrForbidden, f.Owner)
			}
			return h.Backend.Notes(ctx, f)
		}),
	}
}

func (c *Client) Remember(ctx context.Context, in bus.NoteInput) (bus.Note, error) {
	return get[bus.Note](c, ctx, "remember", in)
}

func (c *Client) Forget(ctx context.Context, in bus.ForgetInput) (bus.Note, error) {
	return get[bus.Note](c, ctx, "forget", in)
}

func (c *Client) Notes(ctx context.Context, f bus.NoteFilter) ([]bus.Note, error) {
	return get[[]bus.Note](c, ctx, "notes", f)
}
