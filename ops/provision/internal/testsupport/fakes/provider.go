package fakes

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/provider"
)

type Provider struct {
	mu        sync.Mutex
	resources map[string]ports.ProviderResource
	names     map[string]string
	keys      map[string]provider.HostKey
	creates   int
	allocates int
	destroys  int
	statuses  int
	refusals  []string
}

var (
	_ provider.Contract  = (*Provider)(nil)
	_ ports.HostProvider = (*Provider)(nil)
)

func NewProvider() *Provider {
	return &Provider{
		resources: map[string]ports.ProviderResource{},
		names:     map[string]string{},
		keys:      map[string]provider.HostKey{},
	}
}

func (p *Provider) RecordHostKey(hostID, algorithm, fingerprint string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keys[hostID] = provider.HostKey{Algorithm: algorithm, Fingerprint: fingerprint, Known: true}
}

func (p *Provider) Create(_ context.Context, req provider.CreateRequest) (ports.ProviderResource, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.creates++
	if existing, ok := p.resources[req.HostID]; ok {
		p.names[req.HostID] = req.Name
		return existing, nil
	}
	p.allocates++
	resource := ports.ProviderResource{
		ResourceID:     fmt.Sprintf("i-%016d", p.allocates),
		PrivateAddress: fmt.Sprintf("10.99.1.%d", 10+p.allocates),
	}
	p.resources[req.HostID] = resource
	p.names[req.HostID] = req.Name
	return resource, nil
}

func (p *Provider) Status(_ context.Context, req provider.StatusRequest) (provider.ResourceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.statuses++
	resource, ok := p.resources[req.HostID]
	if !ok {
		return provider.ResourceStatus{Exists: false}, nil
	}
	return provider.ResourceStatus{
		Exists:         true,
		ResourceID:     resource.ResourceID,
		PrivateAddress: resource.PrivateAddress,
	}, nil
}

func (p *Provider) Destroy(_ context.Context, req provider.DestroyRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	existing, ok := p.resources[req.HostID]
	if !ok {
		return nil
	}
	if req.ResourceID != "" && existing.ResourceID != req.ResourceID {
		p.refusals = append(p.refusals, fmt.Sprintf("destroy refused for %s: state holds %s, record says %s", req.HostID, existing.ResourceID, req.ResourceID))
		return fmt.Errorf("fake provider: host %q state holds %q, not the recorded %q; refusing to destroy",
			req.Name, existing.ResourceID, req.ResourceID)
	}
	p.destroys++
	delete(p.resources, req.HostID)
	return nil
}

func (p *Provider) BootstrapAddress(_ context.Context, req provider.BootstrapRequest) (provider.BootstrapAddress, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	resource, ok := p.resources[req.HostID]
	if !ok {
		return provider.BootstrapAddress{}, fmt.Errorf("%w: host %s", provider.ErrNotRecorded, req.HostID)
	}
	return provider.BootstrapAddress{
		Transport:      provider.TransportSSM,
		Address:        resource.ResourceID,
		PrivateAddress: resource.PrivateAddress,
	}, nil
}

func (p *Provider) TrustedHostKey(_ context.Context, req provider.HostKeyRequest) (provider.HostKey, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key, ok := p.keys[req.HostID]
	if !ok {
		return provider.HostKey{}, fmt.Errorf("%w: host %s", provider.ErrHostKeyNotRecorded, req.HostID)
	}
	return key, nil
}

func (p *Provider) CreateHost(ctx context.Context, req ports.ProviderCreateRequest) (ports.ProviderResource, error) {
	return p.Create(ctx, provider.CreateRequest{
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

func (p *Provider) StatusHost(ctx context.Context, req ports.ProviderStatusRequest) (ports.ProviderResourceStatus, error) {
	status, err := p.Status(ctx, provider.StatusRequest{
		HostID:     req.HostID,
		Name:       req.Name,
		Provider:   req.Provider,
		Profile:    req.Profile,
		Region:     req.Region,
		Size:       req.Size,
		ResourceID: req.ResourceID,
	})
	if err != nil {
		return ports.ProviderResourceStatus{}, err
	}
	return ports.ProviderResourceStatus{
		Exists:         status.Exists,
		ResourceID:     status.ResourceID,
		PrivateAddress: status.PrivateAddress,
	}, nil
}

func (p *Provider) DestroyHost(ctx context.Context, req ports.ProviderDestroyRequest) error {
	return p.Destroy(ctx, provider.DestroyRequest{
		HostID:     req.HostID,
		Name:       req.Name,
		Provider:   req.Provider,
		Profile:    req.Profile,
		Region:     req.Region,
		Size:       req.Size,
		ResourceID: req.ResourceID,
	})
}

func (p *Provider) Creates() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.creates
}

func (p *Provider) Allocations() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.allocates
}

func (p *Provider) Destroys() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.destroys
}

func (p *Provider) Statuses() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.statuses
}

func (p *Provider) Resource(hostID string) (ports.ProviderResource, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	resource, ok := p.resources[hostID]
	return resource, ok
}

func (p *Provider) HostIDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	ids := make([]string, 0, len(p.resources))
	for id := range p.resources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (p *Provider) Refusals() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.refusals...)
}

var ErrNoResource = errors.New("fake provider: no resource")
