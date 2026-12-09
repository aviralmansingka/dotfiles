package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type HostKeyStore struct {
	path string

	mu        sync.Mutex
	keys      map[string]HostKey
	resources map[string]string
}

type recordedHostKey struct {
	Algorithm   string `json:"algorithm"`
	Fingerprint string `json:"fingerprint"`
	ResourceID  string `json:"resource_id,omitempty"`
}

func OpenHostKeyStore(path string) (*HostKeyStore, error) {
	if path == "" {
		return nil, errors.New("provider: host key store path is required")
	}
	store := &HostKeyStore{path: path, keys: map[string]HostKey{}, resources: map[string]string{}}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return store, nil
	case err != nil:
		return nil, fmt.Errorf("provider: read host key store: %w", err)
	}
	if len(raw) == 0 {
		return store, nil
	}
	var entries map[string]recordedHostKey
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("provider: host key store is not valid JSON: %w", err)
	}
	for hostID, entry := range entries {
		store.keys[hostID] = HostKey{
			Algorithm:   entry.Algorithm,
			Fingerprint: entry.Fingerprint,
			Known:       true,
		}
		store.resources[hostID] = entry.ResourceID
	}
	return store, nil
}

func (s *HostKeyStore) TrustedHostKey(_ context.Context, hostID, resourceID string) (HostKey, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.keys[hostID]
	if !ok {
		return HostKey{}, false, nil
	}
	if recorded, hasResource := s.resources[hostID]; hasResource && resourceID != "" && recorded != resourceID {
		return HostKey{}, false, nil
	}
	return key, true, nil
}

func (s *HostKeyStore) Record(ctx context.Context, hostID, resourceID string, key HostKey) error {
	if hostID == "" {
		return errors.New("provider: host id is required to record a host key")
	}
	if key.Algorithm == "" || key.Fingerprint == "" {
		return errors.New("provider: a recorded host key needs an algorithm and a fingerprint")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[hostID] = HostKey{Algorithm: key.Algorithm, Fingerprint: key.Fingerprint, Known: true}
	s.resources[hostID] = resourceID
	return s.flushLocked()
}

func (s *HostKeyStore) Path() string { return s.path }

func (s *HostKeyStore) flushLocked() error {
	entries := make(map[string]recordedHostKey, len(s.keys))
	for hostID, key := range s.keys {
		entries[hostID] = recordedHostKey{
			Algorithm:   key.Algorithm,
			Fingerprint: key.Fingerprint,
			ResourceID:  s.resources[hostID],
		}
	}
	encoded, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return fmt.Errorf("provider: encode host key store: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("provider: create host key store directory: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(s.path), ".hostkeys-*")
	if err != nil {
		return fmt.Errorf("provider: create host key store: %w", err)
	}
	tempName := temp.Name()
	defer func() { _ = os.Remove(tempName) }()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("provider: set host key store mode: %w", err)
	}
	if _, err := temp.Write(append(encoded, '\n')); err != nil {
		_ = temp.Close()
		return fmt.Errorf("provider: write host key store: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("provider: close host key store: %w", err)
	}
	if err := os.Rename(tempName, s.path); err != nil {
		return fmt.Errorf("provider: install host key store: %w", err)
	}
	return nil
}
