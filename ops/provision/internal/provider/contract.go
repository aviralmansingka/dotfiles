package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

var (
	ErrNotRecorded          = errors.New("provider: no resource is recorded for this host")
	ErrHostKeyNotRecorded   = errors.New("provider: no trusted host key has been recorded for this host")
	ErrUnsupportedTransport = errors.New("provider: this provider exposes no bootstrap transport")
)

type Transport string

const (
	TransportSSM Transport = "ssm"
)

type CreateRequest struct {
	HostID       string
	Name         string
	Provider     domain.Provider
	Profile      string
	Region       string
	Size         string
	InstanceType string
	DiskGB       int
	Tags         map[string]string
}

type DestroyRequest struct {
	HostID     string
	Name       string
	Provider   domain.Provider
	Profile    string
	Region     string
	Size       string
	ResourceID string
}

type StatusRequest struct {
	HostID     string
	Name       string
	Provider   domain.Provider
	Profile    string
	Region     string
	Size       string
	ResourceID string
}

type ResourceStatus struct {
	Exists         bool
	ResourceID     string
	PrivateAddress string
}

type BootstrapRequest struct {
	HostID     string
	Name       string
	Profile    string
	Region     string
	Size       string
	ResourceID string
}

type BootstrapAddress struct {
	Transport      Transport
	Address        string
	PrivateAddress string
}

type HostKeyRequest struct {
	HostID     string
	Name       string
	ResourceID string
}

type HostKey struct {
	Algorithm   string
	Fingerprint string
	Known       bool
}

type Contract interface {
	Create(ctx context.Context, req CreateRequest) (ports.ProviderResource, error)
	Status(ctx context.Context, req StatusRequest) (ResourceStatus, error)
	Destroy(ctx context.Context, req DestroyRequest) error
	BootstrapAddress(ctx context.Context, req BootstrapRequest) (BootstrapAddress, error)
	TrustedHostKey(ctx context.Context, req HostKeyRequest) (HostKey, error)
}

type Unimplemented struct {
	Name string
}

var _ Contract = (*Unimplemented)(nil)

func NewUnimplemented(name string) *Unimplemented { return &Unimplemented{Name: name} }

func (u *Unimplemented) refusal(operation string) error {
	name := strings.TrimSpace(u.Name)
	if name == "" {
		name = "this provider"
	}
	return &domain.NotImplementedError{
		Component: name + " provider",
		Step:      fmt.Sprintf("%s is not implemented; only AWS is", operation),
	}
}

func (u *Unimplemented) Create(context.Context, CreateRequest) (ports.ProviderResource, error) {
	return ports.ProviderResource{}, u.refusal("create")
}

func (u *Unimplemented) Status(context.Context, StatusRequest) (ResourceStatus, error) {
	return ResourceStatus{}, u.refusal("status")
}

func (u *Unimplemented) Destroy(context.Context, DestroyRequest) error {
	return u.refusal("destroy")
}

func (u *Unimplemented) BootstrapAddress(context.Context, BootstrapRequest) (BootstrapAddress, error) {
	return BootstrapAddress{}, u.refusal("bootstrap-address")
}

func (u *Unimplemented) TrustedHostKey(context.Context, HostKeyRequest) (HostKey, error) {
	return HostKey{}, u.refusal("trusted-host-key")
}
