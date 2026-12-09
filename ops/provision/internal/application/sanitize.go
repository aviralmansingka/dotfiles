package application

import (
	"errors"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

func SanitizeError(err error) domain.JobError {
	if err == nil {
		return domain.JobError{Code: ports.CodeProvisioningFailed, Message: "operation failed", Retryable: true}
	}
	var notImplemented *domain.NotImplementedError
	if errors.As(err, &notImplemented) {
		return domain.JobError{
			Code:      ports.CodeNotImplemented,
			Message:   domain.SanitizeMessage(notImplemented.Error()),
			Retryable: false,
		}
	}
	var invalid *domain.ValidationError
	if errors.As(err, &invalid) {
		return domain.JobError{
			Code:      ports.CodeInvalidRequest,
			Message:   domain.SanitizeMessage(invalid.Error()),
			Retryable: false,
		}
	}
	var agent *domain.AgentNotRegisteredError
	if errors.As(err, &agent) {
		return domain.JobError{
			Code:      ports.CodeAgentUnavailable,
			Message:   domain.SanitizeMessage(agent.Error()),
			Retryable: false,
		}
	}
	var bootstrap *domain.BootstrapIncompleteError
	if errors.As(err, &bootstrap) {
		return domain.JobError{
			Code:      ports.CodeBootstrapIncomplete,
			Message:   domain.SanitizeMessage(bootstrap.Error()),
			Retryable: false,
		}
	}
	var identityErr *domain.IdentityError
	if errors.As(err, &identityErr) {
		return domain.JobError{
			Code:      ports.CodeProvisioningFailed,
			Message:   domain.SanitizeMessage(identityErr.Error()),
			Retryable: false,
		}
	}
	var ambiguous *domain.AmbiguousOwnershipError
	if errors.As(err, &ambiguous) {
		return domain.JobError{
			Code:      ports.CodeProvisioningFailed,
			Message:   domain.SanitizeMessage(ambiguous.Error()),
			Retryable: false,
		}
	}
	var claim *domain.RoleClaimError
	if errors.As(err, &claim) {
		return domain.JobError{
			Code:      ports.CodeProvisioningFailed,
			Message:   domain.SanitizeMessage(claim.Error()),
			Retryable: false,
		}
	}
	var consumed *domain.WrapTokenConsumedError
	if errors.As(err, &consumed) {
		return domain.JobError{
			Code:      ports.CodeProvisioningFailed,
			Message:   domain.SanitizeMessage(consumed.Error()),
			Retryable: false,
		}
	}
	return domain.JobError{
		Code:      ports.CodeProvisioningFailed,
		Message:   domain.SanitizeMessage(err.Error()),
		Retryable: true,
	}
}
