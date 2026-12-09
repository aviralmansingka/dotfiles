package ports_test

import (
	"context"
	"errors"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type failingSource struct{}

func (failingSource) FetchSecret(context.Context, string) (domain.Secret, error) {
	return domain.Secret{}, errors.New("openbao: permission denied")
}

type emptySource struct{}

func (emptySource) FetchSecret(context.Context, string) (domain.Secret, error) {
	return domain.NewSecret("bao:secret/data/fleet/x", nil), nil
}

func TestFetchSecretFromFailsClosed(t *testing.T) {
	t.Parallel()
	const ref = "bao:secret/data/fleet/x"
	if _, err := ports.FetchSecretFrom(context.Background(), nil, ref); err == nil {
		t.Fatal("a nil secret source must be refused")
	}
	if _, err := ports.FetchSecretFrom(context.Background(), failingSource{}, ref); err == nil {
		t.Fatal("a failing read must be refused")
	}
	if _, err := ports.FetchSecretFrom(context.Background(), emptySource{}, ref); err == nil {
		t.Fatal("an empty secret must be refused")
	}
	if _, err := ports.FetchSecretFrom(context.Background(), failingSource{}, "--api-key"); err == nil {
		t.Fatal("an invalid reference must be refused before the read")
	}
}
