package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

type Provider string

const ProviderAWS Provider = "aws"

type HostState string

const (
	HostStateProvisioning HostState = "provisioning"
	HostStateReady        HostState = "ready"
	HostStateFailed       HostState = "failed"
	HostStateDeleting     HostState = "deleting"
	HostStateDeleted      HostState = "deleted"
)

type Host struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Provider       Provider          `json:"provider"`
	Profile        string            `json:"profile"`
	Region         string            `json:"region"`
	Size           string            `json:"size"`
	InstanceType   string            `json:"instance_type"`
	DiskGB         int               `json:"disk_gb"`
	Tags           map[string]string `json:"tags"`
	SecretBundles  []string          `json:"secret_bundles"`
	OwnerClientID  string            `json:"owner_client_id"`
	JobID          string            `json:"job_id"`
	State          HostState         `json:"state"`
	ResourceID     string            `json:"resource_id,omitempty"`
	DeviceID       string            `json:"device_id,omitempty"`
	FlakeRevision  string            `json:"flake_revision,omitempty"`
	PrivateAddress string            `json:"private_address,omitempty"`
	RexURL         string            `json:"rex_url,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	Tombstone      *Tombstone        `json:"tombstone,omitempty"`
	PendingCleanup []CleanupStep     `json:"pending_cleanup,omitempty"`
	DeleteAttempts int               `json:"delete_attempts,omitempty"`
	DeleteJobID    string            `json:"delete_job_id,omitempty"`
}

func (h Host) Clone() Host {
	out := h
	out.Tags = cloneStringMap(h.Tags)
	out.SecretBundles = append([]string(nil), h.SecretBundles...)
	out.PendingCleanup = append([]CleanupStep(nil), h.PendingCleanup...)
	if h.Tombstone != nil {
		tombstone := *h.Tombstone
		tombstone.Released = append([]CleanupStep(nil), h.Tombstone.Released...)
		tombstone.Incomplete = append([]CleanupStep(nil), h.Tombstone.Incomplete...)
		out.Tombstone = &tombstone
	}
	return out
}

func (h *Host) MarkReady(flakeRevision, privateAddress, rexURL string, now time.Time) {
	h.State = HostStateReady
	h.FlakeRevision = flakeRevision
	h.PrivateAddress = privateAddress
	h.RexURL = rexURL
	h.UpdatedAt = now
}

func (h *Host) MarkFailed(now time.Time) {
	if h.State == HostStateDeleted {
		return
	}
	h.State = HostStateFailed
	h.UpdatedAt = now
}

func (h *Host) MarkResource(resourceID, privateAddress string, now time.Time) {
	if resourceID != "" {
		h.ResourceID = resourceID
	}
	if privateAddress != "" {
		h.PrivateAddress = privateAddress
	}
	h.UpdatedAt = now.UTC()
}

func (h *Host) MarkDevice(deviceID string, now time.Time) {
	if deviceID != "" {
		h.DeviceID = deviceID
	}
	h.UpdatedAt = now.UTC()
}

func (h *Host) MarkDeleting(now time.Time) {
	if h.State == HostStateDeleted {
		return
	}
	h.State = HostStateDeleting
	h.UpdatedAt = now.UTC()
}

func (h *Host) BeginTeardown(jobID string, attempt int, now time.Time) {
	if h.State == HostStateDeleted {
		return
	}
	h.State = HostStateDeleting
	h.DeleteAttempts = attempt
	h.DeleteJobID = jobID
	h.UpdatedAt = now.UTC()
}

func (h *Host) MarkDeleted(now time.Time) {
	h.State = HostStateDeleted
	h.UpdatedAt = now
}

func (h *Host) CompleteTeardown(t Tombstone) error {
	if reason := t.Sanitized(); reason != "" {
		return fmt.Errorf("domain: refusing to tombstone host %s: %s", h.ID, reason)
	}
	if !t.Complete() {
		return fmt.Errorf("domain: refusing to tombstone host %s: cleanup is incomplete (%s)", h.ID, IncompleteCleanup(t.Incomplete))
	}
	h.State = HostStateDeleted
	h.Tombstone = &t
	h.PendingCleanup = nil
	h.PrivateAddress = ""
	h.RexURL = ""
	h.FlakeRevision = ""
	h.Tags = nil
	h.UpdatedAt = t.DeletedAt.UTC()
	return nil
}

func (h *Host) MarkCleanupIncomplete(steps []CleanupStep, now time.Time) {
	if h.State == HostStateDeleted {
		return
	}
	h.State = HostStateFailed
	h.PendingCleanup = dedupeSteps(steps)
	h.UpdatedAt = now.UTC()
}

func (h Host) NeedsCleanup() bool {
	return len(h.PendingCleanup) > 0
}

var hostNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

const hostNameForbidden = "/\\;|&$`'\"(){}[]<>\n\r\t*?!#~=+ ,:"

func ValidateHostName(name string) error {
	if name == "" {
		return Invalid("name", "is required")
	}
	if len(name) < 3 || len(name) > 32 {
		return Invalid("name", "must be 3 to 32 characters")
	}
	if strings.ContainsAny(name, hostNameForbidden) {
		return Invalid("name", "must contain only lowercase letters, digits, and inner hyphens")
	}
	if strings.Contains(name, "..") {
		return Invalid("name", "must not contain path traversal")
	}
	if !hostNamePattern.MatchString(name) {
		return Invalid("name", "must start and end with a lowercase letter or digit")
	}
	return nil
}

func ValidateProvider(p string) (Provider, error) {
	provider := Provider(p)
	if provider != ProviderAWS {
		return "", Invalid("provider", fmt.Sprintf("must be %q", ProviderAWS))
	}
	return provider, nil
}
