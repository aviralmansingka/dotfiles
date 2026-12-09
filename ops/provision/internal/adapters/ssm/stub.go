package ssm

import (
	"context"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type Stub struct{}

func NewStub() *Stub { return &Stub{} }

var (
	_ ports.HostEnroller  = (*Stub)(nil)
	_ ports.SSMAgentProbe = (*Stub)(nil)
	_ ports.BootstrapGate = (*Stub)(nil)
)

func (*Stub) Enroll(_ context.Context, _ ports.EnrollRequest) (ports.EnrollResult, error) {
	return ports.EnrollResult{}, &domain.NotImplementedError{
		Component: "ssm enrollment",
		Step:      "enrollment.ssm.parameter_prefix is not configured for this worker",
	}
}

func (*Stub) AwaitRegistration(_ context.Context, _ string) (ports.SSMAgentStatus, error) {
	return ports.SSMAgentStatus{}, &domain.NotImplementedError{
		Component: "ssm agent check",
		Step:      "enrollment.ssm is not configured for this worker",
	}
}

func (*Stub) AwaitBootstrap(_ context.Context, _ string) (ports.BootstrapStatus, error) {
	return ports.BootstrapStatus{}, &domain.NotImplementedError{
		Component: "ssm bootstrap gate",
		Step:      "enrollment.ssm is not configured for this worker",
	}
}
