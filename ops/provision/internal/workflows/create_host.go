package workflows

import (
	"errors"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/application"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const (
	activityStartToClose    = 5 * time.Minute
	activityScheduleToStart = 2 * time.Minute
	milestoneTimeout        = 30 * time.Second
)

const (
	deployStartToClose      = 45 * time.Minute
	deployScheduleToStart   = 5 * time.Minute
	readbackStartToClose    = 10 * time.Minute
	readbackScheduleToStart = 5 * time.Minute
)

const enrollStartToClose = 30 * time.Minute

func activityOptions() workflow.ActivityOptions {
	return workflow.ActivityOptions{
		ScheduleToStartTimeout: activityScheduleToStart,
		StartToCloseTimeout:    activityStartToClose,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:        time.Second,
			BackoffCoefficient:     2,
			MaximumAttempts:        3,
			NonRetryableErrorTypes: []string{ports.CodeNotImplemented, FailureTypePermanent},
		},
	}
}

func deployActivityOptions() workflow.ActivityOptions {
	return workflow.ActivityOptions{
		ScheduleToStartTimeout: deployScheduleToStart,
		StartToCloseTimeout:    deployStartToClose,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:        30 * time.Second,
			BackoffCoefficient:     2,
			MaximumAttempts:        2,
			NonRetryableErrorTypes: []string{ports.CodeNotImplemented, FailureTypePermanent},
		},
	}
}

func readbackActivityOptions() workflow.ActivityOptions {
	return workflow.ActivityOptions{
		ScheduleToStartTimeout: readbackScheduleToStart,
		StartToCloseTimeout:    readbackStartToClose,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:        10 * time.Second,
			BackoffCoefficient:     2,
			MaximumAttempts:        3,
			NonRetryableErrorTypes: []string{ports.CodeNotImplemented, FailureTypePermanent},
		},
	}
}

func enrollActivityOptions() workflow.ActivityOptions {
	return workflow.ActivityOptions{
		ScheduleToStartTimeout: activityScheduleToStart,
		StartToCloseTimeout:    enrollStartToClose,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:        30 * time.Second,
			BackoffCoefficient:     2,
			MaximumAttempts:        2,
			NonRetryableErrorTypes: []string{ports.CodeNotImplemented, FailureTypePermanent},
		},
	}
}

func CreateHostWorkflow(ctx workflow.Context, in CreateHostInput) (Status, error) {
	state := Status{
		HostID:    in.Spec.HostID,
		JobID:     in.JobID,
		Kind:      domain.JobKindCreate,
		State:     domain.JobQueued,
		Stage:     domain.StageQueued,
		UpdatedAt: workflow.Now(ctx),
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
		state.Attempt++
		state.UpdatedAt = workflow.Now(ctx)
	}

	advance(domain.StageCreating)
	var created CreateHostResourceOutput
	if err := workflow.ExecuteActivity(ctx, ActivityCreateHostResource, CreateHostResourceInput{
		HostID:       in.Spec.HostID,
		Name:         in.Spec.Name,
		Provider:     in.Spec.Provider,
		Profile:      in.Spec.Profile,
		Region:       in.Spec.Region,
		Size:         in.Spec.Size,
		InstanceType: in.Spec.InstanceType,
		DiskGB:       in.Spec.DiskGB,
		Tags:         in.Spec.Tags,
	}).Get(ctx, &created); err != nil {
		return fail(ctx, state, err)
	}
	state.ResourceID = created.ResourceID
	state.PrivateAddress = created.PrivateAddress
	record(ctx, state)

	advance(domain.StageEnrolling)
	var agent CheckSSMAgentOutput
	if err := workflow.ExecuteActivity(ctx, ActivityCheckSSMAgent, CheckSSMAgentInput{
		HostID:     in.Spec.HostID,
		InstanceID: created.ResourceID,
	}).Get(ctx, &agent); err != nil {
		return fail(ctx, state, err)
	}
	record(ctx, state)

	var enrolled EnrollHostOutput
	if err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, enrollActivityOptions()), ActivityEnrollHost, EnrollHostInput{
		HostID:         in.Spec.HostID,
		Name:           in.Spec.Name,
		ResourceID:     created.ResourceID,
		PrivateAddress: created.PrivateAddress,
		Profile:        in.Spec.Profile,
		SecretBundles:  in.Spec.SecretBundles,
	}).Get(ctx, &enrolled); err != nil {
		return fail(ctx, state, err)
	}
	state.DeviceID = enrolled.DeviceID
	record(ctx, state)

	advance(domain.StageDeploying)
	deployCtx := workflow.WithActivityOptions(ctx, deployActivityOptions())
	var deployed DeployProfileOutput
	if err := workflow.ExecuteActivity(deployCtx, ActivityDeployProfile, DeployProfileInput{
		HostID:     in.Spec.HostID,
		Name:       in.Spec.Name,
		Profile:    in.Spec.Profile,
		ResourceID: created.ResourceID,
		FlakeRef:   in.Spec.FlakeRef,
	}).Get(ctx, &deployed); err != nil {
		return fail(ctx, state, err)
	}

	readbackCtx := workflow.WithActivityOptions(ctx, readbackActivityOptions())
	var verified ReadBackProfileOutput
	if err := workflow.ExecuteActivity(readbackCtx, ActivityReadBackProfile, ReadBackProfileInput{
		HostID:        in.Spec.HostID,
		Name:          in.Spec.Name,
		ResourceID:    created.ResourceID,
		FlakeRevision: deployed.FlakeRevision,
	}).Get(ctx, &verified); err != nil {
		return fail(ctx, state, err)
	}
	state.FlakeRevision = verified.FlakeRevision
	state.RexURL = verified.RexURL
	record(ctx, state)

	advance(domain.StageAuthorizing)
	if err := workflow.ExecuteActivity(ctx, ActivityAuthorizeHost, AuthorizeHostInput{
		HostID:        in.Spec.HostID,
		Name:          in.Spec.Name,
		Profile:       in.Spec.Profile,
		SecretBundles: in.Spec.SecretBundles,
	}).Get(ctx, nil); err != nil {
		return fail(ctx, state, err)
	}

	advance(domain.StageReady)
	state.State = domain.JobReady
	record(ctx, state)
	return state.Snapshot(), nil
}

func record(ctx workflow.Context, state Status) {
	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		ScheduleToStartTimeout: milestoneTimeout,
		StartToCloseTimeout:    milestoneTimeout,
		RetryPolicy:            &temporal.RetryPolicy{MaximumAttempts: 2},
	})
	_ = workflow.ExecuteActivity(actCtx, ActivityRecordHostMilestone, milestoneInput(state)).Get(actCtx, nil)
}

func milestoneInput(state Status) RecordHostMilestoneInput {
	return RecordHostMilestoneInput{
		HostID:         state.HostID,
		JobID:          state.JobID,
		Kind:           string(state.Kind),
		Stage:          string(state.Stage),
		State:          string(state.State),
		ResourceID:     state.ResourceID,
		DeviceID:       state.DeviceID,
		PrivateAddress: state.PrivateAddress,
		FlakeRevision:  state.FlakeRevision,
		RexURL:         state.RexURL,
		TokensRevoked:  state.TokensRevoked,
		Released:       state.ReleasedSteps(),
		Incomplete:     state.IncompleteSteps(),
		Error:          state.Error,
	}
}

func fail(ctx workflow.Context, state Status, cause error) (Status, error) {
	return terminate(ctx, state, cause)
}

func terminate(ctx workflow.Context, state Status, cause error) (Status, error) {
	var canceled *temporal.CanceledError
	if errors.As(cause, &canceled) || ctx.Err() != nil {
		detached, _ := workflow.NewDisconnectedContext(ctx)
		state.State = domain.JobCanceled
		state.Error = &domain.JobError{
			Code:      ports.CodeCanceled,
			Message:   "job canceled; anything already allocated stays owned and is not destroyed automatically",
			Retryable: false,
		}
		state.UpdatedAt = workflow.Now(detached)
		record(detached, state)
		return state.Snapshot(), temporal.NewCanceledError(state.Error.Message)
	}

	jobErr := application.SanitizeError(cause)
	var activityErr *temporal.ApplicationError
	if errors.As(cause, &activityErr) && activityErr.NonRetryable() {
		jobErr.Retryable = false
	}
	state.State = domain.JobFailed
	state.Error = &jobErr
	state.Attempt++
	state.UpdatedAt = workflow.Now(ctx)
	record(ctx, state)
	return state.Snapshot(), temporal.NewApplicationError(
		jobErr.Message,
		failureType(jobErr.Retryable),
	)
}

func failureType(retryable bool) string {
	if retryable {
		return FailureTypeRetryable
	}
	return FailureTypePermanent
}

func FailureRetryable(typeName string) bool {
	return typeName != FailureTypePermanent
}
