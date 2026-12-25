package ports

import (
	"context"
	"errors"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

type IdentityRole struct {
	Name         string
	HostID       string
	HostName     string
	TokenTTL     time.Duration
	TokenMax     time.Duration
	Renewable    bool
	SecretIDTTL  time.Duration
	SecretIDUses int
}

type IdentityRoleState struct {
	Name   string
	HostID string
	Exists bool
}

type IdentityWrapSpec struct {
	TTL time.Duration
}

type WrappedSecretID struct {
	WrapToken domain.Secret
	Accessor  string
	TTL       time.Duration
}

var ErrTokenUnreadable = errors.New("the server refused to describe the token")

type TokenAccessorInfo struct {
	Accessor string
	Policies []string
	RoleName string
}

type RevocationReport struct {
	TokensRevoked      int
	TokensRemaining    int
	CredentialsDeleted bool
}

type TokenRevocation struct {
	Revoked   int
	Remaining int
}

type CredentialRevocation struct {
	RoleDeleted bool
}

type IdentityBackend interface {
	EnsureAppRole(ctx context.Context, role IdentityRole) (IdentityRoleState, error)
	ReadRoleID(ctx context.Context, roleName string) (string, error)
	MintWrappedSecretID(ctx context.Context, roleName string, spec IdentityWrapSpec) (WrappedSecretID, error)
	DeleteAppRole(ctx context.Context, roleName string) error
	ListTokenAccessors(ctx context.Context) ([]string, error)
	LookupTokenAccessor(ctx context.Context, accessor string) (TokenAccessorInfo, bool, error)
	RevokeTokenAccessor(ctx context.Context, accessor string) error
}

type BootstrapMaterial struct {
	HostID  string
	RoleID  string
	WrapTok domain.Secret
	TTL     time.Duration
}

type BootstrapDelivery interface {
	DeliverBootstrap(ctx context.Context, material BootstrapMaterial) (string, error)
}
