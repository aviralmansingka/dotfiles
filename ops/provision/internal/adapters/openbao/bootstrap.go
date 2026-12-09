package openbao

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const bootstrapFileName = "approle-wrap-token"

const RoleIDFileName = "approle-role-id"

const (
	bootstrapDirMode  = 0o700
	bootstrapFileMode = 0o600
)

type BootstrapConfig struct {
	Dir string
}

type BootstrapWriter struct {
	dir string
}

var _ ports.BootstrapDelivery = (*BootstrapWriter)(nil)

func NewBootstrapWriter(cfg BootstrapConfig) (*BootstrapWriter, error) {
	dir, err := validateBootstrapDir(cfg.Dir)
	if err != nil {
		return nil, err
	}
	return &BootstrapWriter{dir: dir}, nil
}

func (w *BootstrapWriter) DeliverBootstrap(_ context.Context, material ports.BootstrapMaterial) (string, error) {
	if err := domain.ValidateHostID(material.HostID); err != nil {
		return "", err
	}
	if err := domain.ValidateRoleID(material.RoleID); err != nil {
		return "", fmt.Errorf("openbao: refusing to deliver: %w", err)
	}
	token := material.WrapTok.Bytes()
	defer clear(token)
	if len(token) == 0 {
		return "", errors.New("openbao: refusing to deliver an empty wrapping token")
	}
	hostDir := filepath.Join(w.dir, material.HostID)
	if err := os.MkdirAll(hostDir, bootstrapDirMode); err != nil {
		return "", fmt.Errorf("openbao: create bootstrap directory: %w", err)
	}
	if err := os.Chmod(hostDir, bootstrapDirMode); err != nil {
		return "", fmt.Errorf("openbao: set bootstrap directory mode: %w", err)
	}
	if err := writeOwnerOnly(filepath.Join(hostDir, RoleIDFileName), []byte(material.RoleID+"\n")); err != nil {
		return "", err
	}
	path := filepath.Join(hostDir, bootstrapFileName)
	if err := writeOwnerOnly(path, token); err != nil {
		return "", err
	}
	return path, nil
}

func writeOwnerOnly(path string, contents []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, bootstrapFileMode)
	if err != nil {
		return fmt.Errorf("openbao: create bootstrap file: %w", err)
	}
	if _, err := file.Write(contents); err != nil {
		_ = file.Close()
		return fmt.Errorf("openbao: write bootstrap file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("openbao: close bootstrap file: %w", err)
	}
	if err := os.Chmod(path, bootstrapFileMode); err != nil {
		return fmt.Errorf("openbao: set bootstrap file mode: %w", err)
	}
	return nil
}

func validateBootstrapDir(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("openbao: bootstrap directory is required")
	}
	if strings.ContainsAny(dir, "\t\r\n") {
		return "", errors.New("openbao: bootstrap directory must not contain whitespace or control characters")
	}
	clean := filepath.Clean(dir)
	if !filepath.IsAbs(clean) {
		return "", errors.New("openbao: bootstrap directory must be an absolute path")
	}
	if clean == string(filepath.Separator) {
		return "", errors.New("openbao: bootstrap directory must not be the filesystem root")
	}
	slashed := filepath.ToSlash(clean)
	if slashed == "/nix/store" || strings.HasPrefix(slashed, "/nix/store/") {
		return "", errors.New("openbao: bootstrap directory must not be in the Nix store")
	}
	segments := strings.Split(slashed, "/")
	for _, segment := range segments {
		switch segment {
		case ".git", ".terraform":
			return "", fmt.Errorf("openbao: bootstrap directory must not contain a %q segment", segment)
		}
	}
	if strings.HasSuffix(slashed, ".tfstate") || strings.HasSuffix(slashed, ".tfstate.d") {
		return "", errors.New("openbao: bootstrap directory must not be Terraform state")
	}
	for parent := clean; ; parent = filepath.Dir(parent) {
		if _, err := os.Stat(filepath.Join(parent, ".git")); err == nil {
			return "", fmt.Errorf("openbao: bootstrap directory %s is inside a Git checkout", clean)
		}
		next := filepath.Dir(parent)
		if next == parent {
			break
		}
	}
	return clean, nil
}

func BootstrapAge(path string, now time.Time) (time.Duration, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, fmt.Errorf("openbao: stat bootstrap file: %w", err)
	}
	return now.Sub(info.ModTime()), nil
}
