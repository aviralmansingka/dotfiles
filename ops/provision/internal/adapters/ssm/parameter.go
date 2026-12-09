package ssm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

func ValidateParameterName(name string) error {
	if err := domain.ValidateParameterName(name); err != nil {
		return fmt.Errorf("ssm: %w", err)
	}
	return nil
}

type ParameterStoreConfig struct {
	Client  ClientConfig
	TempDir string
}

type ParameterStore struct {
	client  *Client
	tempDir string
}

var _ ports.SSMParameterStore = (*ParameterStore)(nil)

func NewParameterStore(cfg ParameterStoreConfig) (*ParameterStore, error) {
	client, err := NewClient(cfg.Client)
	if err != nil {
		return nil, err
	}
	return &ParameterStore{client: client, tempDir: cfg.TempDir}, nil
}

func (p *ParameterStore) PutSecureParameter(ctx context.Context, req ports.SecureParameterRequest) error {
	if err := ValidateParameterName(req.Name); err != nil {
		return err
	}
	value := req.Value.Bytes()
	defer clear(value)
	if len(value) == 0 {
		return fmt.Errorf("ssm: refusing to store an empty enrollment key at %s", req.Name)
	}

	dir, err := os.MkdirTemp(p.tempDir, "fleet-enroll-param-")
	if err != nil {
		return fmt.Errorf("ssm: create private handoff directory: %w", err)
	}
	defer os.RemoveAll(dir)
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("ssm: set handoff directory mode: %w", err)
	}
	path := filepath.Join(dir, "value")
	if err := os.WriteFile(path, value, 0o600); err != nil {
		return fmt.Errorf("ssm: write handoff file: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("ssm: set handoff file mode: %w", err)
	}

	if _, err := p.client.run(ctx,
		"ssm", "put-parameter",
		"--name", req.Name,
		"--type", "SecureString",
		"--key-id", DefaultKMSKeyID,
		"--value", "file://"+path,
		"--output", "json",
	); err != nil {
		return fmt.Errorf("ssm: store the enrollment parameter %s: %w", req.Name, err)
	}
	return nil
}

func (p *ParameterStore) DeleteParameter(ctx context.Context, name string) error {
	if err := ValidateParameterName(name); err != nil {
		return err
	}
	_, err := p.client.run(ctx, "ssm", "delete-parameter", "--name", name, "--output", "json")
	if err == nil {
		return nil
	}
	if notFound(err, "ParameterNotFound", "does not exist") {
		return nil
	}
	return fmt.Errorf("ssm: delete the enrollment parameter %s: %w", name, err)
}
