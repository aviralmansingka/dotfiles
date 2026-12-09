package workflows

import (
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

const (
	CreateHostWorkflowName = "CreateHostWorkflow"
	DeleteHostWorkflowName = "DeleteHostWorkflow"
)

const StatusQueryName = "status"

const (
	ActivityCreateHostResource    = "CreateHostResource"
	ActivityCheckSSMAgent         = "CheckSSMAgent"
	ActivityEnrollHost            = "EnrollHost"
	ActivityDeployProfile         = "DeployProfile"
	ActivityReadBackProfile       = "ReadBackProfile"
	ActivityAuthorizeHost         = "AuthorizeHost"
	ActivityRevokeHostTokens      = "RevokeHostTokens"
	ActivityRevokeHostCredentials = "RevokeHostCredentials"
	ActivityRemoveDevice          = "RemoveDevice"
	ActivityDestroyHostResource   = "DestroyHostResource"
	ActivityRecordHostMilestone   = "RecordHostMilestone"
)

const (
	FailureTypeRetryable = "ProvisioningFailedRetryable"
	FailureTypePermanent = "ProvisioningFailedPermanent"
)

type HostSpec struct {
	HostID        string            `json:"host_id"`
	Name          string            `json:"name"`
	Provider      string            `json:"provider"`
	Profile       string            `json:"profile"`
	Region        string            `json:"region"`
	Size          string            `json:"size"`
	InstanceType  string            `json:"instance_type"`
	DiskGB        int               `json:"disk_gb"`
	Tags          map[string]string `json:"tags"`
	SecretBundles []string          `json:"secret_bundles"`
	FlakeRef      string            `json:"flake_ref"`
}

type CreateHostInput struct {
	Spec           HostSpec `json:"spec"`
	JobID          string   `json:"job_id"`
	IdempotencyKey string   `json:"idempotency_key"`
	OwnerClientID  string   `json:"owner_client_id"`
}

type DeleteHostInput struct {
	Spec          HostSpec `json:"spec"`
	JobID         string   `json:"job_id"`
	ResourceID    string   `json:"resource_id"`
	DeviceID      string   `json:"device_id"`
	FlakeRevision string   `json:"flake_revision"`
	Attempt       int      `json:"attempt"`
}

type CreateHostResourceInput struct {
	HostID       string            `json:"host_id"`
	Name         string            `json:"name"`
	Provider     string            `json:"provider"`
	Profile      string            `json:"profile"`
	Region       string            `json:"region"`
	Size         string            `json:"size"`
	InstanceType string            `json:"instance_type"`
	DiskGB       int               `json:"disk_gb"`
	Tags         map[string]string `json:"tags"`
}

type CreateHostResourceOutput struct {
	ResourceID     string `json:"resource_id"`
	PrivateAddress string `json:"private_address"`
	Resumed        bool   `json:"resumed"`
}

type EnrollHostInput struct {
	HostID         string   `json:"host_id"`
	Name           string   `json:"name"`
	ResourceID     string   `json:"resource_id"`
	PrivateAddress string   `json:"private_address"`
	Profile        string   `json:"profile"`
	SecretBundles  []string `json:"secret_bundles"`
}

type CheckSSMAgentInput struct {
	HostID     string `json:"host_id"`
	InstanceID string `json:"instance_id"`
}

type CheckSSMAgentOutput struct {
	InstanceID string `json:"instance_id"`
	PingStatus string `json:"ping_status"`
	Online     bool   `json:"online"`
}

type EnrollHostOutput struct {
	DeviceID   string `json:"device_id"`
	TailnetTag string `json:"tailnet_tag"`
	Resumed    bool   `json:"resumed"`
}

type DeployProfileInput struct {
	HostID     string `json:"host_id"`
	Name       string `json:"name"`
	Profile    string `json:"profile"`
	ResourceID string `json:"resource_id"`
	FlakeRef   string `json:"flake_ref"`
}

type DeployProfileOutput struct {
	FlakeRevision string `json:"flake_revision"`
	RexURL        string `json:"rex_url"`
}

type ReadBackProfileInput struct {
	HostID        string `json:"host_id"`
	Name          string `json:"name"`
	ResourceID    string `json:"resource_id"`
	FlakeRevision string `json:"flake_revision"`
}

type ReadBackProfileOutput struct {
	FlakeRevision string   `json:"flake_revision"`
	RexURL        string   `json:"rex_url"`
	Facts         []string `json:"facts,omitempty"`
}

type AuthorizeHostInput struct {
	HostID        string   `json:"host_id"`
	Name          string   `json:"name"`
	Profile       string   `json:"profile"`
	SecretBundles []string `json:"secret_bundles"`
}

type RevokeHostTokensInput struct {
	HostID string `json:"host_id"`
	Name   string `json:"name"`
}

type RevokeHostTokensOutput struct {
	Revoked   int `json:"revoked"`
	Remaining int `json:"remaining"`
}

type RevokeHostCredentialsInput struct {
	HostID        string   `json:"host_id"`
	Name          string   `json:"name"`
	Profile       string   `json:"profile"`
	SecretBundles []string `json:"secret_bundles"`
}

type RemoveDeviceInput struct {
	HostID   string `json:"host_id"`
	HostName string `json:"host_name"`
	DeviceID string `json:"device_id"`
}

type DestroyHostResourceInput struct {
	HostID     string `json:"host_id"`
	Name       string `json:"name"`
	Provider   string `json:"provider"`
	Profile    string `json:"profile"`
	Region     string `json:"region"`
	Size       string `json:"size"`
	ResourceID string `json:"resource_id"`
}

type RecordHostMilestoneInput struct {
	HostID         string           `json:"host_id"`
	JobID          string           `json:"job_id"`
	Kind           string           `json:"kind"`
	Stage          string           `json:"stage"`
	State          string           `json:"state"`
	ResourceID     string           `json:"resource_id"`
	DeviceID       string           `json:"device_id"`
	PrivateAddress string           `json:"private_address"`
	FlakeRevision  string           `json:"flake_revision"`
	RexURL         string           `json:"rex_url"`
	TokensRevoked  int              `json:"tokens_revoked,omitempty"`
	Released       []string         `json:"released,omitempty"`
	Incomplete     []string         `json:"incomplete,omitempty"`
	Error          *domain.JobError `json:"error,omitempty"`
}

type CleanupOutcome struct {
	Step      string `json:"step"`
	Completed bool   `json:"completed"`
	Reason    string `json:"reason,omitempty"`
}

type Status struct {
	HostID         string           `json:"host_id"`
	JobID          string           `json:"job_id"`
	Kind           domain.JobKind   `json:"kind"`
	State          domain.JobState  `json:"state"`
	Stage          domain.Stage     `json:"stage"`
	ResourceID     string           `json:"resource_id"`
	DeviceID       string           `json:"device_id"`
	PrivateAddress string           `json:"private_address"`
	FlakeRevision  string           `json:"flake_revision"`
	RexURL         string           `json:"rex_url"`
	Cleanup        []CleanupOutcome `json:"cleanup,omitempty"`
	TokensRevoked  int              `json:"tokens_revoked,omitempty"`
	Error          *domain.JobError `json:"error,omitempty"`
	UpdatedAt      time.Time        `json:"updated_at"`
	Attempt        int              `json:"attempt"`
}

func (s Status) Snapshot() Status {
	out := s
	if s.Error != nil {
		errCopy := *s.Error
		out.Error = &errCopy
	}
	out.Cleanup = append([]CleanupOutcome(nil), s.Cleanup...)
	return out
}

func (s Status) IncompleteSteps() []string {
	steps := make([]string, 0, len(s.Cleanup))
	for _, outcome := range s.Cleanup {
		if !outcome.Completed {
			steps = append(steps, outcome.Step)
		}
	}
	return steps
}

func (s Status) ReleasedSteps() []string {
	steps := make([]string, 0, len(s.Cleanup))
	for _, outcome := range s.Cleanup {
		if outcome.Completed {
			steps = append(steps, outcome.Step)
		}
	}
	return steps
}
