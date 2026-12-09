package hostsession

import (
	"context"
	"errors"
	"fmt"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type SessionDeps struct {
	Client      ports.HostSessionClient
	Logger      ports.Logger
	TokenPolicy domain.TokenPolicy
}

type SessionService struct {
	client ports.HostSessionClient
	log    ports.Logger
	policy domain.TokenPolicy
}

func NewSessionService(deps SessionDeps) (*SessionService, error) {
	if deps.Client == nil {
		return nil, errors.New("application: host session client is required")
	}
	if deps.Logger == nil {
		return nil, errors.New("application: logger is required")
	}
	policy := deps.TokenPolicy
	if policy == (domain.TokenPolicy{}) {
		policy = domain.DefaultTokenPolicy()
	}
	if err := policy.Validate(); err != nil {
		return nil, fmt.Errorf("application: %w", err)
	}
	return &SessionService{client: deps.Client, log: deps.Logger, policy: policy}, nil
}

func (s *SessionService) LoginFromWrapped(ctx context.Context, roleID string, wrapToken domain.Secret) (ports.HostSession, error) {
	if wrapToken.Empty() {
		return ports.HostSession{}, domain.Invalid("wrapping_token", "is required")
	}
	secretID, err := s.client.UnwrapSecretID(ctx, wrapToken)
	if err != nil {
		return ports.HostSession{}, fmt.Errorf("openbao session: unwrap secret id: %w", err)
	}
	defer secretID.Destroy()
	session, err := s.client.Login(ctx, roleID, secretID)
	if err != nil {
		return ports.HostSession{}, fmt.Errorf("openbao session: login: %w", err)
	}
	if err := s.validate(session); err != nil {
		session.Token.Destroy()
		return ports.HostSession{}, err
	}
	s.log.Info("host.session.login",
		"role", roleID,
		"ttl_seconds", int(session.TTL.Seconds()),
		"renewable", session.Renewable,
	)
	return session, nil
}

func (s *SessionService) Renew(ctx context.Context, token domain.Secret) (ports.HostSession, error) {
	if token.Empty() {
		return ports.HostSession{}, domain.Invalid("token", "is required")
	}
	session, err := s.client.RenewSelf(ctx, token)
	if err != nil {
		return ports.HostSession{}, fmt.Errorf("openbao session: renew: %w", err)
	}
	if err := s.validate(session); err != nil {
		session.Token.Destroy()
		return ports.HostSession{}, err
	}
	s.log.Info("host.session.renewed", "ttl_seconds", int(session.TTL.Seconds()))
	return session, nil
}

func (s *SessionService) Rotate(ctx context.Context, roleName, previousAccessor string) (ports.WrappedSecretID, error) {
	if roleName == "" {
		return ports.WrappedSecretID{}, domain.Invalid("role_name", "is required")
	}
	wrapped, err := s.client.RotateSecretID(ctx, roleName, previousAccessor)
	if err != nil {
		return ports.WrappedSecretID{}, fmt.Errorf("openbao session: rotate secret id: %w", err)
	}
	s.log.Info("host.session.rotate", "role", roleName, "accessor", wrapped.Accessor)
	return wrapped, nil
}

func (s *SessionService) validate(session ports.HostSession) error {
	if session.Token.Empty() {
		return &domain.IdentityError{Operation: "session", Reason: "no token was issued"}
	}
	if session.TTL <= 0 {
		return &domain.IdentityError{Operation: "session", Reason: "issued token has no expiry; a host token must be short-lived"}
	}
	if session.TTL > s.policy.MaxTTL {
		return &domain.IdentityError{
			Operation: "session",
			Reason:    fmt.Sprintf("issued token TTL %s exceeds the hard maximum of %s", session.TTL, s.policy.MaxTTL),
		}
	}
	if !session.Renewable {
		return &domain.IdentityError{Operation: "session", Reason: "issued token is not renewable"}
	}
	return nil
}
