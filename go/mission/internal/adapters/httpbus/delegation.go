package httpbus

import (
	"context"
	"fmt"

	"mission.local/prototype/internal/ports/bus"
)

var _ bus.Delegator = (*Client)(nil)

type delegationKey struct {
	Source   int64 `json:"source,omitempty"`
	Delivery int64 `json:"delivery,omitempty"`
}

func delegationMethods() map[string]method {
	return map[string]method{
		"delegate": call(false, func(ctx context.Context, h *Handler, p string, in bus.DelegateInput) (any, error) {
			if err := as(p, in.Sender); err != nil {
				return nil, err
			}
			d, ok := h.Backend.(bus.Delegator)
			if !ok {
				return nil, fmt.Errorf("%w: this bus cannot record a delegation", bus.ErrInvalid)
			}
			return d.Delegate(ctx, in)
		}),
		"delegation_of": call(false, func(ctx context.Context, h *Handler, _ string, a delegationKey) (any, error) {
			d, ok := h.Backend.(bus.Delegator)
			if !ok {
				return nil, fmt.Errorf("%w: this bus cannot read a delegation", bus.ErrInvalid)
			}
			return d.DelegationOf(ctx, a.Source)
		}),
		"delegation_by_delivery": call(false, func(ctx context.Context, h *Handler, _ string, a delegationKey) (any, error) {
			d, ok := h.Backend.(bus.Delegator)
			if !ok {
				return nil, fmt.Errorf("%w: this bus cannot read a delegation", bus.ErrInvalid)
			}
			return d.DelegationByDelivery(ctx, a.Delivery)
		}),
		"delegations": call(false, func(ctx context.Context, h *Handler, _ string, _ struct{}) (any, error) {
			d, ok := h.Backend.(bus.Delegator)
			if !ok {
				return nil, fmt.Errorf("%w: this bus cannot read delegations", bus.ErrInvalid)
			}
			return d.Delegations(ctx)
		}),
	}
}

func (c *Client) Delegate(ctx context.Context, in bus.DelegateInput) (bus.DelegationResult, error) {
	return get[bus.DelegationResult](c, ctx, "delegate", in)
}

func (c *Client) DelegationOf(ctx context.Context, source int64) (bus.Delegation, error) {
	return get[bus.Delegation](c, ctx, "delegation_of", delegationKey{Source: source})
}

func (c *Client) DelegationByDelivery(ctx context.Context, delivery int64) (bus.Delegation, error) {
	return get[bus.Delegation](c, ctx, "delegation_by_delivery", delegationKey{Delivery: delivery})
}

func (c *Client) Delegations(ctx context.Context) ([]bus.Delegation, error) {
	return get[[]bus.Delegation](c, ctx, "delegations", struct{}{})
}
