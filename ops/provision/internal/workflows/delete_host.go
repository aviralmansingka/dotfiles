package workflows

import (
	"errors"
	"fmt"
	"strings"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/application"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type cleanupLog struct {
	outcomes []CleanupOutcome
}

func (l *cleanupLog) pass(step domain.CleanupStep) {
	l.outcomes = append(l.outcomes, CleanupOutcome{Step: string(step), Completed: true})
}

func (l *cleanupLog) fail(step domain.CleanupStep, reason string) {
	l.outcomes = append(l.outcomes, CleanupOutcome{Step: string(step), Completed: false, Reason: reason})
}

func DeleteHostWorkflow(ctx workflow.Context, in DeleteHostInput) (Status, error) {
	state := Status{
		HostID:        in.Spec.HostID,
		JobID:         in.JobID,
		Kind:          domain.JobKindDelete,
		State:         domain.JobQueued,
		Stage:         domain.StageQueued,
		ResourceID:    in.ResourceID,
		DeviceID:      in.DeviceID,
		FlakeRevision: in.FlakeRevision,
		UpdatedAt:     workflow.Now(ctx),
	}
	if err := workflow.SetQueryHandler(ctx, StatusQueryName, func() (Status, error) {
		return state.Snapshot(), nil
	}); err != nil {
		return state.Snapshot(), err
	}
	ctx = workflow.WithActivityOptions(ctx, activityOptions())

	advance := func(stage domain.Stage) {
		state.Stage = stage
		state.State = domain.JobInProgress
		state.UpdatedAt = workflow.Now(ctx)
		record(ctx, state)
	}

	log := &cleanupLog{}

	advance(domain.StageRevokingAccess)

	var tokens RevokeHostTokensOutput
	if err := workflow.ExecuteActivity(ctx, ActivityRevokeHostTokens, RevokeHostTokensInput{
		HostID: in.Spec.HostID,
		Name:   in.Spec.Name,
	}).Get(ctx, &tokens); err != nil {
		log.fail(domain.CleanupRevokeTokens, reasonOf(err))
	} else {
		state.TokensRevoked = tokens.Revoked
		if tokens.Remaining > 0 {
			log.fail(domain.CleanupRevokeTokens,
				fmt.Sprintf("%d issued token(s) still carry the host policy", tokens.Remaining))
		} else {
			log.pass(domain.CleanupRevokeTokens)
		}
	}
	state.Cleanup = log.outcomes
	record(ctx, state)

	if err := workflow.ExecuteActivity(ctx, ActivityRevokeHostCredentials, RevokeHostCredentialsInput{
		HostID:        in.Spec.HostID,
		Name:          in.Spec.Name,
		Profile:       in.Spec.Profile,
		SecretBundles: in.Spec.SecretBundles,
	}).Get(ctx, nil); err != nil {
		log.fail(domain.CleanupRevokeCredentials, reasonOf(err))
	} else {
		log.pass(domain.CleanupRevokeCredentials)
	}
	state.Cleanup = log.outcomes
	record(ctx, state)

	advance(domain.StageRemovingDevice)
	if err := workflow.ExecuteActivity(ctx, ActivityRemoveDevice, RemoveDeviceInput{
		HostID:   in.Spec.HostID,
		HostName: in.Spec.Name,
		DeviceID: in.DeviceID,
	}).Get(ctx, nil); err != nil {
		log.fail(domain.CleanupRemoveDevice, reasonOf(err))
	} else {
		log.pass(domain.CleanupRemoveDevice)
	}
	state.Cleanup = log.outcomes
	record(ctx, state)

	advance(domain.StageDestroying)
	if err := workflow.ExecuteActivity(ctx, ActivityDestroyHostResource, DestroyHostResourceInput{
		HostID:     in.Spec.HostID,
		Name:       in.Spec.Name,
		Provider:   in.Spec.Provider,
		Profile:    in.Spec.Profile,
		Region:     in.Spec.Region,
		Size:       in.Spec.Size,
		ResourceID: in.ResourceID,
	}).Get(ctx, nil); err != nil {
		log.fail(domain.CleanupDestroyResources, reasonOf(err))
	} else {
		log.pass(domain.CleanupDestroyResources)
	}
	state.Cleanup = log.outcomes
	record(ctx, state)

	if incomplete := state.IncompleteSteps(); len(incomplete) > 0 {
		return partialTeardown(ctx, state)
	}

	advance(domain.StageDeleted)
	state.State = domain.JobDeleted
	record(ctx, state)
	return state.Snapshot(), nil
}

func partialTeardown(ctx workflow.Context, state Status) (Status, error) {
	details := make([]string, 0, len(state.Cleanup))
	for _, outcome := range state.Cleanup {
		if outcome.Completed {
			continue
		}
		if outcome.Reason == "" {
			details = append(details, outcome.Step)
			continue
		}
		details = append(details, outcome.Step+" ("+outcome.Reason+")")
	}
	message := "teardown did not finish; incomplete cleanup: " + strings.Join(details, "; ")

	jobErr := domain.JobError{
		Code:      ports.CodeTeardownIncomplete,
		Message:   message,
		Retryable: true,
	}
	state.State = domain.JobFailed
	state.Error = &jobErr
	state.UpdatedAt = workflow.Now(ctx)
	record(ctx, state)
	return state.Snapshot(), temporal.NewApplicationError(message, FailureTypeRetryable)
}

func reasonOf(err error) string {
	if err == nil {
		return ""
	}
	var canceled *temporal.CanceledError
	if errors.As(err, &canceled) {
		return "the activity was canceled"
	}
	return application.SanitizeError(err).Message
}
