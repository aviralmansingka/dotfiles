package temporaladapter

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.temporal.io/sdk/temporal"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/application"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/workflows"
)

type Activities struct {
	Inventory  ports.HostRepository
	Providers  ports.HostProvider
	Agent      ports.SSMAgentProbe
	Enroller   ports.HostEnroller
	Deployer   ports.ProfileDeployer
	Readback   ports.ProfileReadback
	Authorizer ports.HostAuthorizer
	Tailnet    ports.TailnetDeviceManager
	Clock      ports.Clock
	Logger     ports.Logger
}

func (a *Activities) Validate() error {
	switch {
	case a.Inventory == nil:
		return errors.New("temporal: host inventory is required")
	case a.Providers == nil:
		return errors.New("temporal: host provider is required")
	case a.Enroller == nil:
		return errors.New("temporal: host enroller is required")
	case a.Agent == nil:
		return errors.New("temporal: ssm agent probe is required")
	case a.Deployer == nil:
		return errors.New("temporal: profile deployer is required")
	case a.Readback == nil:
		return errors.New("temporal: profile readback is required")
	case a.Authorizer == nil:
		return errors.New("temporal: host authorizer is required")
	case a.Tailnet == nil:
		return errors.New("temporal: tailnet device manager is required")
	case a.Clock == nil:
		return errors.New("temporal: clock is required")
	case a.Logger == nil:
		return errors.New("temporal: logger is required")
	}
	return nil
}

func (a *Activities) CreateHostResource(ctx context.Context, in workflows.CreateHostResourceInput) (workflows.CreateHostResourceOutput, error) {
	if existing, ok, err := a.recordedResource(ctx, in.HostID); err != nil {
		return workflows.CreateHostResourceOutput{}, a.activityError("create_host_resource", in.HostID, err)
	} else if ok {
		a.log("host.resource.adopted",
			"host_id", in.HostID,
			"resource_id", existing.ResourceID,
			"reason", "the inventory record already owns this resource",
		)
		return workflows.CreateHostResourceOutput{
			ResourceID:     existing.ResourceID,
			PrivateAddress: existing.PrivateAddress,
			Resumed:        true,
		}, nil
	}

	resource, err := a.Providers.CreateHost(ctx, ports.ProviderCreateRequest{
		HostID:       in.HostID,
		Name:         in.Name,
		Provider:     domain.Provider(in.Provider),
		Profile:      in.Profile,
		Region:       in.Region,
		Size:         in.Size,
		InstanceType: in.InstanceType,
		DiskGB:       in.DiskGB,
		Tags:         in.Tags,
	})
	if err != nil {
		return workflows.CreateHostResourceOutput{}, a.activityError("create_host_resource", in.HostID, err)
	}
	if err := a.persistResource(ctx, in.HostID, resource); err != nil {
		return workflows.CreateHostResourceOutput{}, a.activityError("create_host_resource.record", in.HostID, err)
	}
	a.log("host.resource.created", "host_id", in.HostID, "resource_id", resource.ResourceID)
	return workflows.CreateHostResourceOutput{
		ResourceID:     resource.ResourceID,
		PrivateAddress: resource.PrivateAddress,
	}, nil
}

func (a *Activities) recordedResource(ctx context.Context, hostID string) (domain.Host, bool, error) {
	host, err := a.Inventory.GetHost(ctx, hostID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.Host{}, false, nil
	case err != nil:
		return domain.Host{}, false, err
	}
	if host.ResourceID == "" {
		return domain.Host{}, false, nil
	}
	return host, true, nil
}

func (a *Activities) recordedDevice(ctx context.Context, hostID string) (string, bool, error) {
	host, err := a.Inventory.GetHost(ctx, hostID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	if host.DeviceID == "" {
		return "", false, nil
	}
	return host.DeviceID, true, nil
}

func (a *Activities) persistResource(ctx context.Context, hostID string, resource ports.ProviderResource) error {
	now := a.Clock.Now()
	_, err := a.Inventory.UpdateHost(ctx, hostID, func(h *domain.Host) error {
		h.MarkResource(resource.ResourceID, resource.PrivateAddress, now)
		return nil
	})
	return err
}

func (a *Activities) CheckSSMAgent(ctx context.Context, in workflows.CheckSSMAgentInput) (workflows.CheckSSMAgentOutput, error) {
	status, err := a.Agent.AwaitRegistration(ctx, in.InstanceID)
	if err != nil {
		return workflows.CheckSSMAgentOutput{}, a.activityError("check_ssm_agent", in.HostID, err)
	}
	a.log("host.agent.online",
		"host_id", in.HostID,
		"instance_id", status.InstanceID,
		"ping_status", status.PingStatus,
	)
	return workflows.CheckSSMAgentOutput{
		InstanceID: status.InstanceID,
		PingStatus: status.PingStatus,
		Online:     status.Online,
	}, nil
}

func (a *Activities) EnrollHost(ctx context.Context, in workflows.EnrollHostInput) (workflows.EnrollHostOutput, error) {
	if deviceID, ok, err := a.recordedDevice(ctx, in.HostID); err != nil {
		return workflows.EnrollHostOutput{}, a.activityError("enroll_host", in.HostID, err)
	} else if ok {
		a.log("host.enroll.adopted", "host_id", in.HostID, "device_id", deviceID, "reason", "the inventory record already owns this device")
		return workflows.EnrollHostOutput{DeviceID: deviceID, Resumed: true}, nil
	}

	result, err := a.Enroller.Enroll(ctx, ports.EnrollRequest{
		HostID:         in.HostID,
		Name:           in.Name,
		InstanceID:     in.ResourceID,
		PrivateAddress: in.PrivateAddress,
		Profile:        in.Profile,
		SecretBundles:  in.SecretBundles,
	})
	if err != nil {
		return workflows.EnrollHostOutput{}, a.activityError("enroll_host", in.HostID, err)
	}
	if err := a.persistDevice(ctx, in.HostID, result.DeviceID); err != nil {
		return workflows.EnrollHostOutput{}, a.activityError("enroll_host.record", in.HostID, err)
	}
	a.log("host.enrolled",
		"host_id", in.HostID,
		"device_id", result.DeviceID,
		"tailnet_tag", result.TailnetTag,
		"resumed", result.Resumed,
	)
	return workflows.EnrollHostOutput{
		DeviceID:   result.DeviceID,
		TailnetTag: result.TailnetTag,
		Resumed:    result.Resumed,
	}, nil
}

func (a *Activities) persistDevice(ctx context.Context, hostID, deviceID string) error {
	now := a.Clock.Now()
	_, err := a.Inventory.UpdateHost(ctx, hostID, func(h *domain.Host) error {
		h.MarkDevice(deviceID, now)
		return nil
	})
	return err
}

func (a *Activities) DeployProfile(ctx context.Context, in workflows.DeployProfileInput) (workflows.DeployProfileOutput, error) {
	result, err := a.Deployer.DeployProfile(ctx, ports.DeployRequest{
		HostID:     in.HostID,
		Name:       in.Name,
		Profile:    in.Profile,
		FlakeRef:   in.FlakeRef,
		InstanceID: in.ResourceID,
	})
	if err != nil {
		return workflows.DeployProfileOutput{}, a.activityError("deploy_profile", in.HostID, err)
	}
	a.log("host.deployed", "host_id", in.HostID, "flake_revision", result.FlakeRevision)
	return workflows.DeployProfileOutput{FlakeRevision: result.FlakeRevision, RexURL: result.RexURL}, nil
}

func (a *Activities) ReadBackProfile(ctx context.Context, in workflows.ReadBackProfileInput) (workflows.ReadBackProfileOutput, error) {
	result, err := a.Readback.ReadBackProfile(ctx, ports.ReadbackRequest{
		HostID:        in.HostID,
		Name:          in.Name,
		InstanceID:    in.ResourceID,
		FlakeRevision: in.FlakeRevision,
	})
	if err != nil {
		return workflows.ReadBackProfileOutput{}, a.activityError("read_back_profile", in.HostID, err)
	}
	a.log("host.profile.verified",
		"host_id", in.HostID,
		"flake_revision", result.FlakeRevision,
		"rex_url", result.RexURL,
		"facts", strings.Join(result.Facts, ","),
	)
	return workflows.ReadBackProfileOutput{
		FlakeRevision: result.FlakeRevision,
		RexURL:        result.RexURL,
		Facts:         result.Facts,
	}, nil
}

func (a *Activities) AuthorizeHost(ctx context.Context, in workflows.AuthorizeHostInput) error {
	if err := a.Authorizer.AuthorizeHost(ctx, ports.AuthorizeRequest{
		HostID:        in.HostID,
		Name:          in.Name,
		Profile:       in.Profile,
		SecretBundles: in.SecretBundles,
	}); err != nil {
		return a.activityError("authorize_host", in.HostID, err)
	}
	a.log("host.authorized", "host_id", in.HostID)
	return nil
}

func (a *Activities) RevokeHostTokens(ctx context.Context, in workflows.RevokeHostTokensInput) (workflows.RevokeHostTokensOutput, error) {
	report, err := a.Authorizer.RevokeTokens(ctx, ports.AuthorizeRequest{
		HostID: in.HostID,
		Name:   in.Name,
	})
	if err != nil {
		return workflows.RevokeHostTokensOutput{}, a.activityError("revoke_host_tokens", in.HostID, err)
	}
	a.log("host.tokens_revoked",
		"host_id", in.HostID,
		"accessors_revoked", report.Revoked,
		"accessors_remaining", report.Remaining,
	)
	return workflows.RevokeHostTokensOutput{Revoked: report.Revoked, Remaining: report.Remaining}, nil
}

func (a *Activities) RevokeHostCredentials(ctx context.Context, in workflows.RevokeHostCredentialsInput) error {
	if _, err := a.Authorizer.RevokeCredentials(ctx, ports.AuthorizeRequest{
		HostID:        in.HostID,
		Name:          in.Name,
		Profile:       in.Profile,
		SecretBundles: in.SecretBundles,
	}); err != nil {
		return a.activityError("revoke_host_credentials", in.HostID, err)
	}
	a.log("host.credentials_revoked", "host_id", in.HostID)
	return nil
}

func (a *Activities) RemoveDevice(ctx context.Context, in workflows.RemoveDeviceInput) error {
	if strings.TrimSpace(in.DeviceID) == "" {
		return a.activityError("remove_device", in.HostID, &domain.AmbiguousOwnershipError{
			HostID: in.HostID,
			Reason: "the inventory record names no tailnet device id; remove the device by name in the Tailscale admin console",
		})
	}
	if err := a.Tailnet.RemoveDevice(ctx, ports.RemoveDeviceRequest{
		HostID:   in.HostID,
		HostName: in.HostName,
		DeviceID: in.DeviceID,
	}); err != nil {
		return a.activityError("remove_device", in.HostID, err)
	}
	a.log("host.device_removed", "host_id", in.HostID, "device_id", in.DeviceID)
	return nil
}

func (a *Activities) DestroyHostResource(ctx context.Context, in workflows.DestroyHostResourceInput) error {
	if strings.TrimSpace(in.ResourceID) == "" {
		return a.activityError("destroy_host_resource", in.HostID, &domain.AmbiguousOwnershipError{
			HostID: in.HostID,
			Reason: "the inventory record names no provider resource id",
		})
	}
	if err := a.Providers.DestroyHost(ctx, ports.ProviderDestroyRequest{
		HostID:     in.HostID,
		Name:       in.Name,
		Provider:   domain.Provider(in.Provider),
		Profile:    in.Profile,
		Region:     in.Region,
		Size:       in.Size,
		ResourceID: in.ResourceID,
	}); err != nil {
		return a.activityError("destroy_host_resource", in.HostID, err)
	}
	a.log("host.resource.destroyed", "host_id", in.HostID)
	return nil
}

func (a *Activities) RecordHostMilestone(ctx context.Context, in workflows.RecordHostMilestoneInput) error {
	now := a.Clock.Now()
	kind := domain.JobKind(in.Kind)
	released := cleanupSteps(in.Released)
	incomplete := cleanupSteps(in.Incomplete)
	_, err := a.Inventory.UpdateHost(ctx, in.HostID, func(h *domain.Host) error {
		if domain.JobState(in.State) == domain.JobCanceled {
			if kind == domain.JobKindDelete {
				h.MarkCleanupIncomplete(incomplete, now)
			} else {
				h.State = domain.HostStateProvisioning
				h.UpdatedAt = now.UTC()
			}
		} else {
			switch {
			case domain.HostState(in.State) == domain.HostStateReady:
				h.MarkReady(in.FlakeRevision, in.PrivateAddress, in.RexURL, now)
			case domain.JobState(in.State) == domain.JobInProgress && kind == domain.JobKindDelete:
				h.MarkDeleting(now)
			case domain.HostState(in.State) == domain.HostStateFailed && kind == domain.JobKindDelete:
				h.MarkCleanupIncomplete(incomplete, now)
			case domain.HostState(in.State) == domain.HostStateFailed:
				h.MarkFailed(now)
			case domain.HostState(in.State) == domain.HostStateDeleted:
				tombstone := domain.NewTombstone(now, released, incomplete, in.TokensRevoked)
				return h.CompleteTeardown(tombstone)
			default:
				h.State = domain.HostStateProvisioning
				h.UpdatedAt = now.UTC()
			}
		}
		if in.ResourceID != "" {
			h.MarkResource(in.ResourceID, in.PrivateAddress, now)
		}
		if in.DeviceID != "" {
			h.MarkDevice(in.DeviceID, now)
		}
		if in.PrivateAddress != "" {
			h.PrivateAddress = in.PrivateAddress
		}
		if in.FlakeRevision != "" {
			h.FlakeRevision = in.FlakeRevision
		}
		if in.RexURL != "" {
			h.RexURL = in.RexURL
		}
		return nil
	})
	if err != nil {
		return err
	}
	a.log("host.milestone",
		"host_id", in.HostID,
		"stage", in.Stage,
		"state", in.State,
		"incomplete", strings.Join(in.Incomplete, ","),
	)
	return nil
}

func cleanupSteps(names []string) []domain.CleanupStep {
	if len(names) == 0 {
		return nil
	}
	steps := make([]domain.CleanupStep, 0, len(names))
	for _, name := range names {
		step := domain.CleanupStep(name)
		if step.Validate() != nil {
			continue
		}
		steps = append(steps, step)
	}
	return steps
}

func (a *Activities) activityError(operation, hostID string, err error) error {
	jobErr := application.SanitizeError(err)
	a.log("activity.failed", "operation", operation, "host_id", hostID, "code", jobErr.Code, "error", jobErr.Message)
	var notImplemented *domain.NotImplementedError
	var invalid *domain.ValidationError
	var agent *domain.AgentNotRegisteredError
	var bootstrap *domain.BootstrapIncompleteError
	var notReady *domain.ProfileNotReadyError
	var claim *domain.RoleClaimError
	var consumed *domain.WrapTokenConsumedError
	var identityErr *domain.IdentityError
	var ambiguous *domain.AmbiguousOwnershipError
	switch {
	case errors.As(err, &notImplemented), errors.As(err, &invalid), errors.As(err, &agent),
		errors.As(err, &bootstrap),
		errors.As(err, &notReady), errors.As(err, &claim), errors.As(err, &consumed),
		errors.As(err, &identityErr), errors.As(err, &ambiguous):
		return temporal.NewNonRetryableApplicationError(jobErr.Message, jobErr.Code, nil)
	default:
		return fmt.Errorf("%s: %s", operation, jobErr.Message)
	}
}

func (a *Activities) log(msg string, kv ...any) {
	if a.Logger == nil {
		return
	}
	a.Logger.Info(msg, kv...)
}
