package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type IdentityDeps struct {
	Backend     ports.IdentityBackend
	Delivery    ports.BootstrapDelivery
	Logger      ports.Logger
	TokenPolicy domain.TokenPolicy
	LoginPolicy domain.LoginCredentialPolicy
	WrapTTL     time.Duration
}

type IdentityService struct {
	backend     ports.IdentityBackend
	delivery    ports.BootstrapDelivery
	log         ports.Logger
	tokenPolicy domain.TokenPolicy
	loginPolicy domain.LoginCredentialPolicy
	wrapTTL     time.Duration
}

var _ ports.HostAuthorizer = (*IdentityService)(nil)

func NewIdentityService(deps IdentityDeps) (*IdentityService, error) {
	switch {
	case deps.Backend == nil:
		return nil, errors.New("application: openbao identity backend is required")
	case deps.Delivery == nil:
		return nil, errors.New("application: bootstrap delivery is required")
	case deps.Logger == nil:
		return nil, errors.New("application: logger is required")
	}
	tokenPolicy := deps.TokenPolicy
	if tokenPolicy == (domain.TokenPolicy{}) {
		tokenPolicy = domain.DefaultTokenPolicy()
	}
	if err := tokenPolicy.Validate(); err != nil {
		return nil, fmt.Errorf("application: %w", err)
	}
	loginPolicy := deps.LoginPolicy
	if loginPolicy == (domain.LoginCredentialPolicy{}) {
		loginPolicy = domain.DefaultLoginCredentialPolicy()
	}
	if err := loginPolicy.Validate(); err != nil {
		return nil, fmt.Errorf("application: %w", err)
	}
	wrapTTL := deps.WrapTTL
	if wrapTTL <= 0 {
		wrapTTL = domain.BootstrapWrapTTL
	}
	return &IdentityService{
		backend:     deps.Backend,
		delivery:    deps.Delivery,
		log:         deps.Logger,
		tokenPolicy: tokenPolicy,
		loginPolicy: loginPolicy,
		wrapTTL:     wrapTTL,
	}, nil
}

func (s *IdentityService) AuthorizeHost(ctx context.Context, req ports.AuthorizeRequest) error {
	identity, err := domain.NewHostIdentity(req.HostID, req.Name)
	if err != nil {
		return err
	}
	bundles := domain.SortBundles(req.SecretBundles)
	for _, ref := range bundles {
		if err := identity.ValidateHostBundle(ref); err != nil {
			return err
		}
	}
	state, err := s.backend.EnsureAppRole(ctx, ports.IdentityRole{
		Name:         identity.RoleName,
		HostID:       identity.HostID,
		HostName:     identity.HostName,
		TokenTTL:     s.tokenPolicy.TTL,
		TokenMax:     s.tokenPolicy.MaxTTL,
		Renewable:    s.tokenPolicy.Renewable,
		SecretIDTTL:  s.loginPolicy.SecretIDTTL,
		SecretIDUses: s.loginPolicy.SecretIDUses,
	})
	if err != nil {
		return identityFailure("role", identity.HostID, err)
	}
	if state.HostID != "" && state.HostID != identity.HostID {
		return &domain.RoleClaimError{
			RoleName:    identity.RoleName,
			ClaimedHost: state.HostID,
			RequestedBy: identity.HostID,
		}
	}

	roleID, err := s.backend.ReadRoleID(ctx, identity.RoleName)
	if err != nil {
		return identityFailure("read_role_id", identity.HostID, err)
	}
	if err := domain.ValidateRoleID(roleID); err != nil {
		return identityFailure("read_role_id", identity.HostID, err)
	}

	wrapped, err := s.backend.MintWrappedSecretID(ctx, identity.RoleName, ports.IdentityWrapSpec{TTL: s.wrapTTL})
	if err != nil {
		return identityFailure("mint_wrapped_secret_id", identity.HostID, err)
	}
	defer wrapped.WrapToken.Destroy()

	path, err := s.delivery.DeliverBootstrap(ctx, ports.BootstrapMaterial{
		HostID:  identity.HostID,
		RoleID:  roleID,
		WrapTok: wrapped.WrapToken,
		TTL:     wrapped.TTL,
	})
	if err != nil {
		return identityFailure("deliver_bootstrap", identity.HostID, err)
	}

	s.log.Info("host.identity.authorized",
		"host_id", identity.HostID,
		"role", identity.RoleName,
		"policy", domain.FleetHostPolicyName,
		"bundles", len(bundles),
		"wrap_ttl_seconds", int(wrapped.TTL.Seconds()),
		"bootstrap_path", path,
	)
	return nil
}

func (s *IdentityService) RevokeTokens(ctx context.Context, req ports.AuthorizeRequest) (ports.TokenRevocation, error) {
	identity, err := domain.NewHostIdentity(req.HostID, req.Name)
	if err != nil {
		return ports.TokenRevocation{}, err
	}
	revoked, remaining, err := s.revokeIssuedTokens(ctx, identity)
	if err != nil {
		return ports.TokenRevocation{Revoked: revoked, Remaining: remaining}, identityFailure("revoke_tokens", identity.HostID, err)
	}
	s.log.Info("host.identity.tokens_revoked",
		"host_id", identity.HostID,
		"role", identity.RoleName,
		"accessors_revoked", revoked,
		"accessors_remaining", remaining,
	)
	return ports.TokenRevocation{Revoked: revoked, Remaining: remaining}, nil
}

func (s *IdentityService) RevokeCredentials(ctx context.Context, req ports.AuthorizeRequest) (ports.CredentialRevocation, error) {
	identity, err := domain.NewHostIdentity(req.HostID, req.Name)
	if err != nil {
		return ports.CredentialRevocation{}, err
	}
	report := ports.CredentialRevocation{}
	if err := s.backend.DeleteAppRole(ctx, identity.RoleName); err != nil {
		return report, identityFailure("revoke_role", identity.HostID, err)
	}
	report.RoleDeleted = true
	s.log.Info("host.identity.credentials_revoked",
		"host_id", identity.HostID,
		"role", identity.RoleName,
	)
	return report, nil
}

func (s *IdentityService) revokeIssuedTokens(ctx context.Context, identity domain.HostIdentity) (revoked, remaining int, err error) {
	accessors, err := s.backend.ListTokenAccessors(ctx)
	if err != nil {
		return 0, 0, err
	}
	var unreadable error
	skipped, readable := 0, 0
	for _, accessor := range accessors {
		info, found, lookupErr := s.backend.LookupTokenAccessor(ctx, accessor)
		if errors.Is(lookupErr, ports.ErrTokenUnreadable) {
			unreadable = lookupErr
			skipped++
			continue
		}
		if lookupErr != nil {
			return revoked, remaining, lookupErr
		}
		if found {
			readable++
		}
		if !found || info.RoleName != identity.RoleName {
			continue
		}
		if revokeErr := s.backend.RevokeTokenAccessor(ctx, accessor); revokeErr != nil {
			remaining++
			continue
		}
		revoked++
	}
	if unreadable != nil && readable == 0 {
		return revoked, remaining, unreadable
	}
	if skipped > 0 {
		s.log.Warn("host.identity.tokens_unreadable",
			"host_id", identity.HostID,
			"accessors_skipped", skipped,
			"reason", "the server lists them and answers for others, so their tokens no longer exist",
		)
	}
	return revoked, remaining, nil
}

func identityFailure(operation, hostID string, err error) error {
	var claim *domain.RoleClaimError
	if errors.As(err, &claim) {
		return claim
	}
	var consumed *domain.WrapTokenConsumedError
	if errors.As(err, &consumed) {
		return consumed
	}
	var invalid *domain.ValidationError
	if errors.As(err, &invalid) {
		return invalid
	}
	var notImplemented *domain.NotImplementedError
	if errors.As(err, &notImplemented) {
		return notImplemented
	}
	return &domain.IdentityError{Operation: operation, HostID: hostID, Reason: domain.SanitizeMessage(err.Error())}
}

func (s *IdentityService) LoginCredentialPolicy() domain.LoginCredentialPolicy { return s.loginPolicy }
