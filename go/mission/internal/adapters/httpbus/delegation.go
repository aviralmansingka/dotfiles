package httpbus

import (
	"context"
	"fmt"

	"mission.local/prototype/internal/ports/bus"
)

var (
	_ bus.Delegator         = (*Client)(nil)
	_ bus.DelegationBlocker = (*Client)(nil)
)

type delegationKey struct {
	Delivery int64 `json:"delivery,omitempty"`
}

type blockDelegationInput struct {
	Delivery int64  `json:"delivery"`
	Host     string `json:"host,omitempty"`
	Reason   string `json:"reason"`
}

type blockDelegationResult struct {
	Message   bus.Message `json:"message"`
	Duplicate bool        `json:"duplicate"`
}

func delegationMethods() map[string]method {
	return map[string]method{
		"delegate": call(false, func(ctx context.Context, h *Handler, p string, in []bus.DelegateInput) (any, error) {
			for _, one := range in {
				if err := as(p, one.Sender); err != nil {
					return nil, err
				}
			}
			d, ok := h.Backend.(bus.Delegator)
			if !ok {
				return nil, fmt.Errorf("%w: this bus cannot record a delegation", bus.ErrInvalid)
			}
			return d.Delegate(ctx, in...)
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
		"block_delegation": call(false, func(ctx context.Context, h *Handler, p string, in blockDelegationInput) (any, error) {
			d, reads := h.Backend.(bus.Delegator)
			b, blocks := h.Backend.(bus.DelegationBlocker)
			if !reads || !blocks {
				return nil, fmt.Errorf("%w: this bus cannot block a delegation", bus.ErrInvalid)
			}
			del, err := d.DelegationByDelivery(ctx, in.Delivery)
			if err != nil {
				return nil, err
			}
			if err := as(p, del.Sender); err != nil {
				return nil, err
			}
			m, dup, err := b.BlockDelegation(ctx, in.Delivery, in.Host, in.Reason)
			return blockDelegationResult{Message: m, Duplicate: dup}, err
		}),
	}
}

func (c *Client) Delegate(ctx context.Context, in ...bus.DelegateInput) ([]bus.DelegationResult, error) {
	return get[[]bus.DelegationResult](c, ctx, "delegate", in)
}

func (c *Client) DelegationByDelivery(ctx context.Context, delivery int64) (bus.Delegation, error) {
	return get[bus.Delegation](c, ctx, "delegation_by_delivery", delegationKey{Delivery: delivery})
}

func (c *Client) Delegations(ctx context.Context) ([]bus.Delegation, error) {
	return get[[]bus.Delegation](c, ctx, "delegations", struct{}{})
}

func (c *Client) BlockDelegation(ctx context.Context, delivery int64, host, reason string) (bus.Message, bool, error) {
	res, err := get[blockDelegationResult](c, ctx, "block_delegation", blockDelegationInput{Delivery: delivery, Host: host, Reason: reason})
	return res.Message, res.Duplicate, err
}
