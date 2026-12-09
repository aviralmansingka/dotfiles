package temporaladapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/application"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/workflows"
)

const (
	createJobPrefix = "create-"
	deleteJobPrefix = "delete-"
)

type Orchestrator struct {
	client    client.Client
	namespace string
	taskQueue string
	log       ports.Logger
}

var _ ports.JobOrchestrator = (*Orchestrator)(nil)

func NewOrchestrator(c client.Client, namespace, taskQueue string, log ports.Logger) (*Orchestrator, error) {
	if c == nil {
		return nil, errors.New("temporal: client is required")
	}
	if namespace == "" {
		return nil, errors.New("temporal: namespace is required")
	}
	if taskQueue == "" {
		return nil, errors.New("temporal: task queue is required")
	}
	if log == nil {
		return nil, errors.New("temporal: logger is required")
	}
	return &Orchestrator{client: c, namespace: namespace, taskQueue: taskQueue, log: log}, nil
}

func (o *Orchestrator) Namespace() string { return o.namespace }

func (o *Orchestrator) startOptions(jobID string) client.StartWorkflowOptions {
	return client.StartWorkflowOptions{
		ID:                                       jobID,
		TaskQueue:                                o.taskQueue,
		WorkflowIDReusePolicy:                    enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		WorkflowExecutionErrorWhenAlreadyStarted: true,
		WorkflowExecutionTimeout:                 3 * time.Hour,
	}
}

func (o *Orchestrator) StartCreateHost(ctx context.Context, spec ports.CreateHostSpec) (ports.JobRef, error) {
	run, err := o.client.ExecuteWorkflow(ctx, o.startOptions(spec.JobID), workflows.CreateHostWorkflowName, workflows.CreateHostInput{
		Spec: workflows.HostSpec{
			HostID:        spec.HostID,
			Name:          spec.Name,
			Provider:      string(spec.Provider),
			Profile:       spec.Profile,
			Region:        spec.Region,
			Size:          spec.Size,
			InstanceType:  spec.InstanceType,
			DiskGB:        spec.DiskGB,
			Tags:          spec.Tags,
			SecretBundles: spec.SecretBundles,
			FlakeRef:      spec.FlakeRef,
		},
		JobID:          spec.JobID,
		IdempotencyKey: spec.IdempotencyKey,
		OwnerClientID:  spec.OwnerClientID,
	})
	if err != nil {
		if isAlreadyStarted(err) {
			o.log.Info("job.already_started", "job_id", spec.JobID, "host_id", spec.HostID)
			return ports.JobRef{JobID: spec.JobID, HostID: spec.HostID}, nil
		}
		return ports.JobRef{}, fmt.Errorf("temporal: start create workflow: %w", err)
	}
	return ports.JobRef{JobID: run.GetID(), RunID: run.GetRunID(), HostID: spec.HostID}, nil
}

func (o *Orchestrator) StartDeleteHost(ctx context.Context, spec ports.DeleteHostSpec) (ports.JobRef, error) {
	run, err := o.client.ExecuteWorkflow(ctx, o.startOptions(spec.JobID), workflows.DeleteHostWorkflowName, workflows.DeleteHostInput{
		Spec: workflows.HostSpec{
			HostID:        spec.HostID,
			Name:          spec.Name,
			Provider:      string(spec.Provider),
			Profile:       spec.Profile,
			Region:        spec.Region,
			Size:          spec.Size,
			SecretBundles: spec.SecretBundles,
		},
		JobID:      spec.JobID,
		ResourceID: spec.ResourceID,
		DeviceID:   spec.DeviceID,
		Attempt:    spec.Attempt,
	})
	if err != nil {
		if isAlreadyStarted(err) {
			o.log.Info("job.already_started", "job_id", spec.JobID, "host_id", spec.HostID)
			return ports.JobRef{JobID: spec.JobID, HostID: spec.HostID}, nil
		}
		return ports.JobRef{}, fmt.Errorf("temporal: start delete workflow: %w", err)
	}
	return ports.JobRef{JobID: run.GetID(), RunID: run.GetRunID(), HostID: spec.HostID}, nil
}

func (o *Orchestrator) DescribeJob(ctx context.Context, handle ports.JobHandle) (ports.JobView, error) {
	description, err := o.client.DescribeWorkflowExecution(ctx, handle.JobID, handle.RunID)
	if err != nil {
		var notFound *serviceerror.NotFound
		if errors.As(err, &notFound) {
			return ports.JobView{}, domain.ErrNotFound
		}
		return ports.JobView{}, fmt.Errorf("temporal: describe job: %w", err)
	}
	info := description.GetWorkflowExecutionInfo()
	runID := handle.RunID
	if runID == "" && info.GetExecution() != nil {
		runID = info.GetExecution().GetRunId()
	}
	view := ports.JobView{
		JobID:     handle.JobID,
		Kind:      kindFromJobID(handle.JobID),
		RunID:     runID,
		State:     domain.JobInProgress,
		Stage:     domain.StageQueued,
		CreatedAt: timestampOrZero(info.GetStartTime()),
		UpdatedAt: timestampOrZero(info.GetStartTime()),
	}
	if closeTime := info.GetCloseTime(); closeTime != nil {
		view.UpdatedAt = closeTime.AsTime().UTC()
	}

	switch info.GetStatus() {
	case enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING:
		o.applyRunningStatus(ctx, handle.JobID, runID, &view)
	case enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED:
		o.applyCompletedResult(ctx, handle.JobID, runID, &view)
	case enumspb.WORKFLOW_EXECUTION_STATUS_CANCELED:
		view.State = domain.JobCanceled
		if view.Stage == "" {
			view.Stage = domain.StageQueued
		}
	case enumspb.WORKFLOW_EXECUTION_STATUS_FAILED,
		enumspb.WORKFLOW_EXECUTION_STATUS_TERMINATED,
		enumspb.WORKFLOW_EXECUTION_STATUS_TIMED_OUT:
		o.applyFailure(ctx, handle.JobID, runID, &view)
	default:
	}
	if view.HostID == "" {
		view.HostID = hostIDFromQuery(ctx, o.client, handle.JobID, runID)
	}
	if view.HostID == "" {
		view.HostID = strings.TrimPrefix(strings.TrimPrefix(handle.JobID, createJobPrefix), deleteJobPrefix)
	}
	return view, nil
}

func (o *Orchestrator) applyRunningStatus(ctx context.Context, jobID, runID string, view *ports.JobView) {
	value, err := o.client.QueryWorkflow(ctx, jobID, runID, workflows.StatusQueryName)
	if err != nil {
		o.log.Warn("job.query_failed", "job_id", jobID, "error", domain.SanitizeMessage(err.Error()))
		return
	}
	var status workflows.Status
	if err := value.Get(&status); err != nil {
		o.log.Warn("job.query_decode_failed", "job_id", jobID, "error", domain.SanitizeMessage(err.Error()))
		return
	}
	applyStatus(status, view)
}

func (o *Orchestrator) applyCompletedResult(ctx context.Context, jobID, runID string, view *ports.JobView) {
	var status workflows.Status
	if err := o.client.GetWorkflow(ctx, jobID, runID).Get(ctx, &status); err != nil {
		o.log.Warn("job.result_failed", "job_id", jobID, "error", domain.SanitizeMessage(err.Error()))
		return
	}
	applyStatus(status, view)
}

func (o *Orchestrator) applyFailure(ctx context.Context, jobID, runID string, view *ports.JobView) {
	view.State = domain.JobFailed
	if view.Stage == "" {
		view.Stage = domain.StageQueued
	}
	err := o.client.GetWorkflow(ctx, jobID, runID).Get(ctx, nil)
	if err == nil {
		return
	}
	jobErr := jobErrorFromExecution(err)
	view.Error = &jobErr
}

func applyStatus(status workflows.Status, view *ports.JobView) {
	view.HostID = status.HostID
	view.Kind = status.Kind
	view.State = status.State
	view.Stage = status.Stage
	view.Error = status.Error
	view.IncompleteCleanup = status.IncompleteSteps()
	if !status.UpdatedAt.IsZero() {
		view.UpdatedAt = status.UpdatedAt.UTC()
	}
}

func jobErrorFromExecution(err error) domain.JobError {
	var appErr *temporal.ApplicationError
	if errors.As(err, &appErr) {
		return domain.JobError{
			Code:      codeFromFailureType(appErr.Type()),
			Message:   domain.SanitizeMessage(appErr.Message()),
			Retryable: workflows.FailureRetryable(appErr.Type()),
		}
	}
	return application.SanitizeError(err)
}

func codeFromFailureType(typeName string) string {
	switch typeName {
	case ports.CodeNotImplemented:
		return ports.CodeNotImplemented
	case ports.CodeInvalidRequest:
		return ports.CodeInvalidRequest
	default:
		return ports.CodeProvisioningFailed
	}
}

func isAlreadyStarted(err error) bool {
	var alreadyStarted *serviceerror.WorkflowExecutionAlreadyStarted
	return errors.As(err, &alreadyStarted)
}

func kindFromJobID(jobID string) domain.JobKind {
	if strings.HasPrefix(jobID, deleteJobPrefix) {
		return domain.JobKindDelete
	}
	return domain.JobKindCreate
}

func hostIDFromQuery(ctx context.Context, c client.Client, jobID, runID string) string {
	value, err := c.QueryWorkflow(ctx, jobID, runID, workflows.StatusQueryName)
	if err != nil {
		return ""
	}
	var status workflows.Status
	if err := value.Get(&status); err != nil {
		return ""
	}
	return status.HostID
}

func timestampOrZero(ts *timestamppb.Timestamp) time.Time {
	if ts == nil {
		return time.Time{}
	}
	return ts.AsTime().UTC()
}
