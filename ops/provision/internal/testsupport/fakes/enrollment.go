package fakes

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type Tailnet struct {
	mu             sync.Mutex
	devices        []ports.TailnetDevice
	usedKeys       map[string]string
	joins          int
	removals       int
	absentRemovals int
	lookupErr      error
}

func NewTailnet() *Tailnet {
	return &Tailnet{usedKeys: map[string]string{}}
}

var (
	_ ports.DeviceLookup         = (*Tailnet)(nil)
	_ ports.TailnetDeviceManager = (*Tailnet)(nil)
)

var ErrAuthKeyReused = fmt.Errorf("tailnet: auth key was already used")

func (t *Tailnet) Join(hostName, tag, authKey string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if authKey == "" {
		return "", fmt.Errorf("tailnet: join needs an auth key")
	}
	if existing, used := t.usedKeys[authKey]; used {
		return "", fmt.Errorf("%w (already registered device %s)", ErrAuthKeyReused, existing)
	}
	t.joins++
	deviceID := fmt.Sprintf("n%04d", t.joins)
	t.usedKeys[authKey] = deviceID
	t.devices = append(t.devices, ports.TailnetDevice{
		ID:    deviceID,
		Name:  hostName,
		State: ports.TailnetDeviceStateRunning,
		Tags:  []string{tag},
	})
	return deviceID, nil
}

func (t *Tailnet) FailLookup(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lookupErr = err
}

func (t *Tailnet) LookupDevice(_ context.Context, query ports.DeviceQuery) (ports.TailnetDevice, bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.lookupErr != nil {
		return ports.TailnetDevice{}, false, t.lookupErr
	}
	for _, device := range t.devices {
		if device.Name == query.HostName && device.HasTag(query.Tag) {
			return device, true, nil
		}
	}
	return ports.TailnetDevice{}, false, nil
}

func (t *Tailnet) Devices() []ports.TailnetDevice {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]ports.TailnetDevice(nil), t.devices...)
}

func (t *Tailnet) JoinCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.joins
}

func (t *Tailnet) SetState(name, state string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.devices {
		if t.devices[i].Name == name {
			t.devices[i].State = state
		}
	}
}

func (t *Tailnet) RemoveDevice(_ context.Context, req ports.RemoveDeviceRequest) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if strings.TrimSpace(req.DeviceID) == "" {
		return &domain.AmbiguousOwnershipError{
			HostID: req.HostID,
			Reason: "the inventory record names no tailnet device id",
		}
	}
	for i := range t.devices {
		if t.devices[i].ID != req.DeviceID {
			continue
		}
		t.devices = append(t.devices[:i], t.devices[i+1:]...)
		t.removals++
		return nil
	}
	t.absentRemovals++
	return nil
}

func (t *Tailnet) Removals() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.removals
}

func (t *Tailnet) AbsentRemovals() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.absentRemovals
}

func (t *Tailnet) DeviceByID(id string) (ports.TailnetDevice, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, device := range t.devices {
		if device.ID == id {
			return device, true
		}
	}
	return ports.TailnetDevice{}, false
}

type Secrets struct {
	mu      sync.Mutex
	values  map[string]string
	refs    []string
	readErr error
}

func NewSecrets(values map[string]string) *Secrets {
	return &Secrets{values: values}
}

var _ ports.SecretSource = (*Secrets)(nil)

func (s *Secrets) FailWith(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readErr = err
}

func (s *Secrets) FetchSecret(_ context.Context, ref string) (domain.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refs = append(s.refs, ref)
	if s.readErr != nil {
		return domain.Secret{}, s.readErr
	}
	value, ok := s.values[ref]
	if !ok {
		return domain.Secret{}, fmt.Errorf("fake secret source: %s not found", ref)
	}
	return domain.NewSecret(ref, []byte(value)), nil
}

func (s *Secrets) Refs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.refs...)
}

type Minter struct {
	mu       sync.Mutex
	key      string
	err      error
	requests []ports.AuthKeyRequest
}

func NewMinter(key string) *Minter { return &Minter{key: key} }

var _ ports.AuthKeyMinter = (*Minter)(nil)

func (m *Minter) FailWith(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
}

func (m *Minter) MintAuthKey(_ context.Context, req ports.AuthKeyRequest) (ports.AuthKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return ports.AuthKey{}, m.err
	}
	m.requests = append(m.requests, req)
	return ports.AuthKey{
		ID:      "key-0001",
		Key:     domain.NewSecret("fake:authkey", []byte(m.key)),
		Tailnet: "fake",
	}, nil
}

func (m *Minter) MintCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.requests)
}

func (m *Minter) Requests() []ports.AuthKeyRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]ports.AuthKeyRequest(nil), m.requests...)
}

type Enroller struct {
	mu       sync.Mutex
	tailnet  *Tailnet
	err      error
	calls    []ports.EnrollRequest
	nextKey  int
	keyValue string
}

func NewEnroller(tailnet *Tailnet) *Enroller {
	return &Enroller{tailnet: tailnet}
}

var _ ports.HostEnroller = (*Enroller)(nil)

func (e *Enroller) FailWith(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.err = err
}

func (e *Enroller) Enroll(_ context.Context, req ports.EnrollRequest) (ports.EnrollResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return ports.EnrollResult{}, e.err
	}
	e.calls = append(e.calls, req)
	if e.tailnet == nil {
		return ports.EnrollResult{DeviceID: "n-fake"}, nil
	}
	e.nextKey++
	key := fmt.Sprintf("%s-auth-%d", strings.TrimSpace(e.keyValue), e.nextKey)
	deviceID, err := e.tailnet.Join(req.Name, req.TailnetTag, key)
	if err != nil {
		return ports.EnrollResult{}, err
	}
	return ports.EnrollResult{DeviceID: deviceID}, nil
}

func (e *Enroller) CallCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.calls)
}

func (e *Enroller) Requests() []ports.EnrollRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]ports.EnrollRequest(nil), e.calls...)
}
