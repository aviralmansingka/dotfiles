package ports

import (
	"context"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

type Clock interface {
	Now() time.Time
}

type IDGenerator interface {
	NewID(prefix string) string
}

type Logger interface {
	Info(msg string, kv ...any)
	Warn(msg string, kv ...any)
	Error(msg string, kv ...any)
}

type Principal struct {
	ClientID string
}

type JobHandle struct {
	JobID string
	RunID string
}

type JobRef struct {
	JobID  string
	RunID  string
	HostID string
}

type JobView struct {
	JobID             string
	HostID            string
	Kind              domain.JobKind
	State             domain.JobState
	Stage             domain.Stage
	Error             *domain.JobError
	CreatedAt         time.Time
	UpdatedAt         time.Time
	RunID             string
	IncompleteCleanup []string
}

type CreateHostSpec struct {
	JobID          string
	HostID         string
	Name           string
	Provider       domain.Provider
	Profile        string
	Region         string
	Size           string
	InstanceType   string
	DiskGB         int
	Tags           map[string]string
	SecretBundles  []string
	FlakeRef       string
	IdempotencyKey string
	OwnerClientID  string
}

type DeleteHostSpec struct {
	JobID         string
	HostID        string
	Name          string
	Provider      domain.Provider
	Profile       string
	Region        string
	Size          string
	ResourceID    string
	DeviceID      string
	SecretBundles []string
	Attempt       int
}

type JobOrchestrator interface {
	StartCreateHost(ctx context.Context, spec CreateHostSpec) (JobRef, error)
	StartDeleteHost(ctx context.Context, spec DeleteHostSpec) (JobRef, error)
	DescribeJob(ctx context.Context, handle JobHandle) (JobView, error)
}

type HostRepository interface {
	CreateHost(ctx context.Context, host domain.Host) (domain.Host, bool, error)
	GetHost(ctx context.Context, id string) (domain.Host, error)
	ListHosts(ctx context.Context) ([]domain.Host, error)
	UpdateHost(ctx context.Context, id string, mutate func(h *domain.Host) error) (domain.Host, error)
}

type IdempotencyRecord struct {
	Key         string
	Fingerprint string
	ResourceID  string
	JobID       string
	Kind        domain.JobKind
	CreatedAt   time.Time
}

type RequestLedger interface {
	Reserve(ctx context.Context, record IdempotencyRecord) (existing IdempotencyRecord, created bool, err error)
	Lookup(ctx context.Context, key string) (IdempotencyRecord, bool, error)
	Release(ctx context.Context, key string) error
}

type TokenStore interface {
	LookupToken(ctx context.Context, tokenDigestHex string) (TokenRecord, bool, error)
}

type TokenRecord struct {
	ClientID    string
	Description string
	Revoked     bool
}

type ProviderCreateRequest struct {
	HostID       string
	Name         string
	Provider     domain.Provider
	Profile      string
	Region       string
	Size         string
	InstanceType string
	DiskGB       int
	Tags         map[string]string
}

type ProviderResource struct {
	ResourceID     string
	PrivateAddress string
}

type ProviderDestroyRequest struct {
	HostID     string
	Name       string
	Provider   domain.Provider
	Profile    string
	Region     string
	Size       string
	ResourceID string
}

type ProviderStatusRequest struct {
	HostID     string
	Name       string
	Provider   domain.Provider
	Profile    string
	Region     string
	Size       string
	ResourceID string
}

type ProviderResourceStatus struct {
	Exists         bool
	ResourceID     string
	PrivateAddress string
}

type HostProvider interface {
	CreateHost(ctx context.Context, req ProviderCreateRequest) (ProviderResource, error)
	StatusHost(ctx context.Context, req ProviderStatusRequest) (ProviderResourceStatus, error)
	DestroyHost(ctx context.Context, req ProviderDestroyRequest) error
}

type EnrollRequest struct {
	HostID         string
	Name           string
	InstanceID     string
	PrivateAddress string
	Profile        string
	TailnetTag     string
	KeyPolicy      domain.AuthKeyPolicy
	SecretBundles  []string
}

func (r EnrollRequest) KeyPolicyOrDefault() domain.AuthKeyPolicy {
	if r.KeyPolicy == (domain.AuthKeyPolicy{}) {
		return domain.ApprovedAuthKeyPolicy()
	}
	return r.KeyPolicy
}

type EnrollResult struct {
	DeviceID   string
	TailnetTag string
	Resumed    bool
}

type HostEnroller interface {
	Enroll(ctx context.Context, req EnrollRequest) (EnrollResult, error)
}

type DeployRequest struct {
	HostID     string
	Name       string
	Profile    string
	FlakeRef   string
	InstanceID string
}

type DeployResult struct {
	FlakeRevision string
	RexURL        string
}

type ProfileDeployer interface {
	DeployProfile(ctx context.Context, req DeployRequest) (DeployResult, error)
}

type ReadbackRequest struct {
	HostID        string
	Name          string
	InstanceID    string
	FlakeRevision string
}

type ReadbackResult struct {
	FlakeRevision string
	RexURL        string
	RexPath       string
	Facts         []string
}

type ProfileReadback interface {
	ReadBackProfile(ctx context.Context, req ReadbackRequest) (ReadbackResult, error)
}

type AuthorizeRequest struct {
	HostID        string
	Name          string
	Profile       string
	SecretBundles []string
}

type HostAuthorizer interface {
	AuthorizeHost(ctx context.Context, req AuthorizeRequest) error
	RevokeTokens(ctx context.Context, req AuthorizeRequest) (TokenRevocation, error)
	RevokeCredentials(ctx context.Context, req AuthorizeRequest) (CredentialRevocation, error)
}

type RemoveDeviceRequest struct {
	HostID   string
	HostName string
	DeviceID string
}

type TailnetDeviceManager interface {
	RemoveDevice(ctx context.Context, req RemoveDeviceRequest) error
}

const TailnetDeviceStateRunning = "running"

type DeviceQuery struct {
	HostName string
	Tag      string
}

type TailnetDevice struct {
	ID    string
	Name  string
	State string
	Tags  []string
}

func (d TailnetDevice) Running() bool { return d.State == TailnetDeviceStateRunning }

func (d TailnetDevice) HasTag(tag string) bool {
	for _, candidate := range d.Tags {
		if candidate == tag {
			return true
		}
	}
	return false
}

type DeviceLookup interface {
	LookupDevice(ctx context.Context, query DeviceQuery) (TailnetDevice, bool, error)
}

type AuthKeyRequest struct {
	HostID   string
	HostName string
	Tag      string
	Policy   domain.AuthKeyPolicy
}

type AuthKey struct {
	ID      string
	Key     domain.Secret
	Expiry  time.Time
	Tailnet string
}

type AuthKeyMinter interface {
	MintAuthKey(ctx context.Context, req AuthKeyRequest) (AuthKey, error)
}

type SSMRunRequest struct {
	InstanceID string
	Comment    string
	Command    string
}

type SSMRunResult struct {
	InstanceID string
	Comment    string
	Status     string
	ExitCode   int
	Stdout     string
	Stderr     string
}

type SSMRunner interface {
	RunCommand(ctx context.Context, req SSMRunRequest) (SSMRunResult, error)
}

type SecureParameterRequest struct {
	Name  string
	Value domain.Secret
}

type SSMParameterStore interface {
	PutSecureParameter(ctx context.Context, req SecureParameterRequest) error
	DeleteParameter(ctx context.Context, name string) error
}

type SSMAgentStatus struct {
	InstanceID string
	PingStatus string
	Online     bool
	LastPing   time.Time
}

type SSMAgentProbe interface {
	AwaitRegistration(ctx context.Context, instanceID string) (SSMAgentStatus, error)
}

type BootstrapStatus struct {
	InstanceID  string
	Sentinel    string
	CompletedAt string
	Waited      time.Duration
}

type BootstrapGate interface {
	AwaitBootstrap(ctx context.Context, instanceID string) (BootstrapStatus, error)
}
