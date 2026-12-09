package ports

import (
	"context"
	"fmt"
	"strings"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

type SecretSource interface {
	FetchSecret(ctx context.Context, ref string) (domain.Secret, error)
}

func FetchSecretFrom(ctx context.Context, src SecretSource, ref string) (domain.Secret, error) {
	if src == nil {
		return domain.Secret{}, fmt.Errorf("secret source is not configured")
	}
	if err := domain.ValidateSecretRef(ref); err != nil {
		return domain.Secret{}, err
	}
	secret, err := src.FetchSecret(ctx, ref)
	if err != nil {
		return domain.Secret{}, fmt.Errorf("read secret %s: %w", ref, err)
	}
	if secret.Empty() {
		return domain.Secret{}, fmt.Errorf("secret %s is empty", ref)
	}
	if strings.TrimSpace(string(secret.Bytes())) == "" {
		return domain.Secret{}, fmt.Errorf("secret %s is blank", ref)
	}
	return secret, nil
}
