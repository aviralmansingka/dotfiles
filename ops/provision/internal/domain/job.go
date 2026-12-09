package domain

import (
	"fmt"
	"time"
)

type JobKind string

const (
	JobKindCreate JobKind = "create_host"
	JobKindDelete JobKind = "delete_host"
)

type JobState string

const (
	JobQueued     JobState = "queued"
	JobInProgress JobState = "in_progress"
	JobReady      JobState = "ready"
	JobFailed     JobState = "failed"
	JobCanceled   JobState = "canceled"
	JobDeleted    JobState = "deleted"
)

type Stage string

const (
	StageQueued      Stage = "queued"
	StageCreating    Stage = "creating"
	StageEnrolling   Stage = "enrolling"
	StageDeploying   Stage = "deploying"
	StageAuthorizing Stage = "authorizing"
	StageReady       Stage = "ready"

	StageRevokingAccess Stage = "revoking_access"
	StageRemovingDevice Stage = "removing_device"
	StageDestroying     Stage = "destroying"
	StageDeleted        Stage = "deleted"
)

var (
	createLadder = []Stage{
		StageQueued, StageCreating, StageEnrolling, StageDeploying, StageAuthorizing, StageReady,
	}
	deleteLadder = []Stage{
		StageQueued, StageRevokingAccess, StageRemovingDevice, StageDestroying, StageDeleted,
	}
)

func Ladder(kind JobKind) ([]Stage, error) {
	switch kind {
	case JobKindCreate:
		return append([]Stage(nil), createLadder...), nil
	case JobKindDelete:
		return append([]Stage(nil), deleteLadder...), nil
	default:
		return nil, fmt.Errorf("unknown job kind %q", kind)
	}
}

func NextStage(kind JobKind, current Stage) (Stage, bool) {
	ladder, err := Ladder(kind)
	if err != nil {
		return "", false
	}
	for i, s := range ladder {
		if s == current && i+1 < len(ladder) {
			return ladder[i+1], true
		}
	}
	return "", false
}

func CanTransition(kind JobKind, from, to Stage) bool {
	if from == to {
		return true
	}
	ladder, err := Ladder(kind)
	if err != nil {
		return false
	}
	fromIdx, toIdx := -1, -1
	for i, s := range ladder {
		if s == from {
			fromIdx = i
		}
		if s == to {
			toIdx = i
		}
	}
	if fromIdx < 0 || toIdx < 0 {
		return false
	}
	return toIdx > fromIdx
}

type JobError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type Job struct {
	ID        string    `json:"id"`
	HostID    string    `json:"host_id"`
	Kind      JobKind   `json:"kind"`
	State     JobState  `json:"state"`
	Stage     Stage     `json:"stage"`
	Error     *JobError `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func NewJob(id, hostID string, kind JobKind, now time.Time) Job {
	return Job{
		ID:        id,
		HostID:    hostID,
		Kind:      kind,
		State:     JobQueued,
		Stage:     StageQueued,
		CreatedAt: now.UTC(),
		UpdatedAt: now.UTC(),
	}
}

func (j *Job) Advance(stage Stage, now time.Time) error {
	if !CanTransition(j.Kind, j.Stage, stage) {
		return fmt.Errorf("job %s: illegal %s transition %q -> %q", j.ID, j.Kind, j.Stage, stage)
	}
	j.Stage = stage
	j.UpdatedAt = now.UTC()
	switch stage {
	case StageReady:
		j.State = JobReady
	case StageDeleted:
		j.State = JobDeleted
	case StageQueued:
		j.State = JobQueued
	default:
		j.State = JobInProgress
	}
	return nil
}

func (j *Job) Fail(jobErr JobError, now time.Time) {
	j.State = JobFailed
	j.Error = &jobErr
	j.UpdatedAt = now.UTC()
}

func (j Job) Terminal() bool {
	switch j.State {
	case JobReady, JobFailed, JobDeleted:
		return true
	default:
		return false
	}
}
