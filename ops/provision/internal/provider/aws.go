package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type HostKeySource interface {
	TrustedHostKey(ctx context.Context, hostID, resourceID string) (HostKey, bool, error)
}

type AWSIdentity struct {
	base  ports.HostProvider
	hosts HostKeySource
}

var _ Contract = (*AWSIdentity)(nil)

func NewAWSIdentity(base ports.HostProvider, hosts HostKeySource) (*AWSIdentity, error) {
	if base == nil {
		return nil, errors.New("provider: aws host provider is required")
	}
	if hosts == nil {
		return nil, errors.New("provider: host key source is required")
	}
	return &AWSIdentity{base: base, hosts: hosts}, nil
}

func (a *AWSIdentity) Create(ctx context.Context, req CreateRequest) (ports.ProviderResource, error) {
	return a.base.CreateHost(ctx, ports.ProviderCreateRequest{
		HostID:       req.HostID,
		Name:         req.Name,
		Provider:     req.Provider,
		Profile:      req.Profile,
		Region:       req.Region,
		Size:         req.Size,
		InstanceType: req.InstanceType,
		DiskGB:       req.DiskGB,
		Tags:         req.Tags,
	})
}

func (a *AWSIdentity) Status(ctx context.Context, req StatusRequest) (ResourceStatus, error) {
	status, err := a.base.StatusHost(ctx, ports.ProviderStatusRequest{
		HostID:     req.HostID,
		Name:       req.Name,
		Provider:   req.Provider,
		Profile:    req.Profile,
		Region:     req.Region,
		Size:       req.Size,
		ResourceID: req.ResourceID,
	})
	if err != nil {
		return ResourceStatus{}, err
	}
	return ResourceStatus{
		Exists:         status.Exists,
		ResourceID:     status.ResourceID,
		PrivateAddress: status.PrivateAddress,
	}, nil
}

func (a *AWSIdentity) Destroy(ctx context.Context, req DestroyRequest) error {
	return a.base.DestroyHost(ctx, ports.ProviderDestroyRequest{
		HostID:     req.HostID,
		Name:       req.Name,
		Provider:   req.Provider,
		Profile:    req.Profile,
		Region:     req.Region,
		Size:       req.Size,
		ResourceID: req.ResourceID,
	})
}

func (a *AWSIdentity) BootstrapAddress(ctx context.Context, req BootstrapRequest) (BootstrapAddress, error) {
	instanceID := strings.TrimSpace(req.ResourceID)
	if instanceID == "" {
		status, err := a.Status(ctx, StatusRequest{
			HostID:   req.HostID,
			Name:     req.Name,
			Provider: domain.ProviderAWS,
			Profile:  req.Profile,
			Region:   req.Region,
			Size:     req.Size,
		})
		if err != nil {
			return BootstrapAddress{}, err
		}
		if !status.Exists {
			return BootstrapAddress{}, fmt.Errorf("%w: host %s", ErrNotRecorded, req.HostID)
		}
		instanceID = status.ResourceID
	}
	if instanceID == "" {
		return BootstrapAddress{}, fmt.Errorf("%w: host %s", ErrUnsupportedTransport, req.HostID)
	}
	return BootstrapAddress{
		Transport: TransportSSM,
		Address:   instanceID,
	}, nil
}

func (a *AWSIdentity) TrustedHostKey(ctx context.Context, req HostKeyRequest) (HostKey, error) {
	key, found, err := a.hosts.TrustedHostKey(ctx, req.HostID, req.ResourceID)
	if err != nil {
		return HostKey{}, err
	}
	if !found || strings.TrimSpace(key.Fingerprint) == "" {
		return HostKey{}, fmt.Errorf("%w: host %s", ErrHostKeyNotRecorded, req.HostID)
	}
	key.Known = true
	return key, nil
}
