package domain

import (
	"errors"
	"fmt"
	"time"
)

var (
	ErrNotFound            = errors.New("resource not found")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different request")
	ErrHostDeleted         = errors.New("host is deleted")
)

type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return "invalid request: " + e.Message
	}
	return fmt.Sprintf("invalid request: %s: %s", e.Field, e.Message)
}

func Invalid(field, message string) *ValidationError {
	return &ValidationError{Field: field, Message: message}
}

type NotImplementedError struct {
	Component string
	Step      string
}

func (e *NotImplementedError) Error() string {
	return fmt.Sprintf("%s is not implemented in S01: %s", e.Component, e.Step)
}

type AmbiguousOwnershipError struct {
	HostID string
	Reason string
}

func (e *AmbiguousOwnershipError) Error() string {
	return fmt.Sprintf("refusing to destroy host %s: ownership is ambiguous (%s); reconcile the provider record by hand", e.HostID, e.Reason)
}

type ProfileNotReadyError struct {
	HostID string
	Fact   string
	Reason string
}

func (e *ProfileNotReadyError) Error() string {
	reason := e.Reason
	if reason == "" {
		reason = "the host did not report it"
	}
	return fmt.Sprintf("host %s did not pass the profile readback: %s (%s)", e.HostID, e.Fact, reason)
}

type AgentNotRegisteredError struct {
	InstanceID string
	Waited     time.Duration
	PingStatus string
}

func (e *AgentNotRegisteredError) Error() string {
	status := e.PingStatus
	if status == "" {
		status = "never registered"
	}
	return fmt.Sprintf("ssm agent on instance %s did not come online within %s (ping status: %s); enrollment fails closed and does not fall back to ssh",
		e.InstanceID, e.Waited.Round(time.Second), status)
}

type BootstrapIncompleteError struct {
	InstanceID    string
	Sentinel      string
	Waited        time.Duration
	CloudInitTail string
}

func (e *BootstrapIncompleteError) Error() string {
	tail := e.CloudInitTail
	if tail == "" {
		tail = "no cloud-init log line could be read"
	}
	return fmt.Sprintf("host %s did not write %s within %s, so cloud-init has not finished its bootstrap; enrollment fails closed and mints nothing (last cloud-init line: %s)",
		e.InstanceID, e.Sentinel, e.Waited.Round(time.Second), tail)
}
