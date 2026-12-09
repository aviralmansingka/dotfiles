package tailscale

import (
	"context"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type Stub struct{}

func NewStub() *Stub { return &Stub{} }

var _ ports.TailnetDeviceManager = (*Stub)(nil)

func (*Stub) RemoveDevice(_ context.Context, _ ports.RemoveDeviceRequest) error {
	return &domain.NotImplementedError{
		Component: "tailscale device manager",
		Step:      "S03 enrolls devices and S07 revokes them",
	}
}
