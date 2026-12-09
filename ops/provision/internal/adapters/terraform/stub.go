package terraform

import (
	"context"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type Stub struct{}

func NewStub() *Stub { return &Stub{} }

var _ ports.HostProvider = (*Stub)(nil)

func (*Stub) CreateHost(_ context.Context, _ ports.ProviderCreateRequest) (ports.ProviderResource, error) {
	return ports.ProviderResource{}, &domain.NotImplementedError{
		Component: "terraform aws provider stub",
		Step:      "compose the real AWS provider (terraform.NewAWS) instead",
	}
}

func (*Stub) StatusHost(_ context.Context, _ ports.ProviderStatusRequest) (ports.ProviderResourceStatus, error) {
	return ports.ProviderResourceStatus{}, &domain.NotImplementedError{
		Component: "terraform aws provider stub",
		Step:      "compose the real AWS provider (terraform.NewAWS) instead",
	}
}

func (*Stub) DestroyHost(_ context.Context, _ ports.ProviderDestroyRequest) error {
	return &domain.NotImplementedError{
		Component: "terraform aws provider stub",
		Step:      "compose the real AWS provider (terraform.NewAWS) instead",
	}
}
