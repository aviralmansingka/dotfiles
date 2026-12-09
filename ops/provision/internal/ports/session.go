package ports

import (
	"context"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

type HostSession struct {
	Token     domain.Secret
	TTL       time.Duration
	Renewable bool
	Accessor  string
}

type HostSessionClient interface {
	UnwrapSecretID(ctx context.Context, wrapToken domain.Secret) (domain.Secret, error)
	Login(ctx context.Context, roleID string, secretID domain.Secret) (HostSession, error)
	RenewSelf(ctx context.Context, token domain.Secret) (HostSession, error)
	RotateSecretID(ctx context.Context, roleName string, previousAccessor string) (WrappedSecretID, error)
}
