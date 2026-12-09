package httpapi

import (
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type createHostRequest struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Profile  string `json:"profile"`
	Region   string `json:"region"`
	Size     string `json:"size"`
}

func (r createHostRequest) toDomain() domain.CreateHostRequest {
	return domain.CreateHostRequest{
		Provider: r.Provider,
		Name:     r.Name,
		Profile:  r.Profile,
		Region:   r.Region,
		Size:     r.Size,
	}
}

type acceptedResponse struct {
	HostID string `json:"host_id"`
	JobID  string `json:"job_id"`
}

type jobErrorResponse struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type jobResponse struct {
	JobID             string            `json:"job_id"`
	HostID            string            `json:"host_id"`
	Kind              string            `json:"kind"`
	State             string            `json:"state"`
	Stage             string            `json:"stage"`
	Error             *jobErrorResponse `json:"error"`
	Retryable         bool              `json:"retryable"`
	RunID             string            `json:"run_id,omitempty"`
	CreatedAt         string            `json:"created_at,omitempty"`
	UpdatedAt         string            `json:"updated_at,omitempty"`
	IncompleteCleanup []string          `json:"incomplete_cleanup,omitempty"`
}

func toJobResponse(job ports.JobView) jobResponse {
	response := jobResponse{
		JobID:             job.JobID,
		HostID:            job.HostID,
		Kind:              string(job.Kind),
		State:             string(job.State),
		Stage:             string(job.Stage),
		RunID:             job.RunID,
		CreatedAt:         formatTime(job.CreatedAt),
		UpdatedAt:         formatTime(job.UpdatedAt),
		IncompleteCleanup: job.IncompleteCleanup,
	}
	if job.Error != nil {
		response.Error = &jobErrorResponse{
			Code:      job.Error.Code,
			Message:   job.Error.Message,
			Retryable: job.Error.Retryable,
		}
		response.Retryable = job.Error.Retryable
	}
	return response
}

type hostResponse struct {
	HostID         string             `json:"host_id"`
	Name           string             `json:"name"`
	Provider       string             `json:"provider"`
	Profile        string             `json:"profile"`
	Region         string             `json:"region"`
	Size           string             `json:"size"`
	State          string             `json:"state"`
	JobID          string             `json:"job_id"`
	FlakeRevision  string             `json:"flake_revision"`
	PrivateAddress string             `json:"private_address"`
	RexURL         string             `json:"rex_url"`
	Ready          bool               `json:"ready"`
	Tags           map[string]string  `json:"tags,omitempty"`
	CreatedAt      string             `json:"created_at,omitempty"`
	UpdatedAt      string             `json:"updated_at,omitempty"`
	ResourceID     string             `json:"resource_id,omitempty"`
	DeviceID       string             `json:"device_id,omitempty"`
	DeleteJobID    string             `json:"delete_job_id,omitempty"`
	PendingCleanup []string           `json:"pending_cleanup,omitempty"`
	Tombstone      *tombstoneResponse `json:"tombstone,omitempty"`
}

type tombstoneResponse struct {
	DeletedAt             string   `json:"deleted_at"`
	Released              []string `json:"released"`
	Incomplete            []string `json:"incomplete,omitempty"`
	TokenAccessorsRevoked int      `json:"token_accessors_revoked"`
	Policy                string   `json:"policy"`
}

func toHostResponse(host domain.Host) hostResponse {
	response := hostResponse{
		HostID:         host.ID,
		Name:           host.Name,
		Provider:       string(host.Provider),
		Profile:        host.Profile,
		Region:         host.Region,
		Size:           host.Size,
		State:          string(host.State),
		JobID:          host.JobID,
		FlakeRevision:  host.FlakeRevision,
		PrivateAddress: host.PrivateAddress,
		RexURL:         host.RexURL,
		Ready:          host.State == domain.HostStateReady,
		Tags:           host.Tags,
		CreatedAt:      formatTime(host.CreatedAt),
		UpdatedAt:      formatTime(host.UpdatedAt),
		ResourceID:     host.ResourceID,
		DeviceID:       host.DeviceID,
		DeleteJobID:    host.DeleteJobID,
	}
	for _, step := range host.PendingCleanup {
		response.PendingCleanup = append(response.PendingCleanup, string(step))
	}
	if host.Tombstone != nil {
		tombstone := &tombstoneResponse{
			DeletedAt:             formatTime(host.Tombstone.DeletedAt),
			TokenAccessorsRevoked: host.Tombstone.TokenAccessorsRevoked,
			Policy:                host.Tombstone.Policy,
		}
		for _, step := range host.Tombstone.Released {
			tombstone.Released = append(tombstone.Released, string(step))
		}
		for _, step := range host.Tombstone.Incomplete {
			tombstone.Incomplete = append(tombstone.Incomplete, string(step))
		}
		response.Tombstone = tombstone
	}
	return response
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
