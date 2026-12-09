package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

type CleanupStep string

const (
	CleanupRevokeTokens      CleanupStep = "openbao_tokens"
	CleanupRevokeCredentials CleanupStep = "openbao_credentials"
	CleanupRemoveDevice      CleanupStep = "tailscale_device"
	CleanupDestroyResources  CleanupStep = "terraform_resources"
)

var CleanupSteps = []CleanupStep{
	CleanupRevokeTokens,
	CleanupRevokeCredentials,
	CleanupRemoveDevice,
	CleanupDestroyResources,
}

func (s CleanupStep) Validate() error {
	for _, known := range CleanupSteps {
		if s == known {
			return nil
		}
	}
	return fmt.Errorf("domain: %q is not a teardown step", string(s))
}

const TombstonePolicy = "identifiers, cleanup outcomes, and cost-relevant shape only; no addresses, URLs, revisions, or credential references"

type Tombstone struct {
	DeletedAt             time.Time     `json:"deleted_at"`
	Released              []CleanupStep `json:"released"`
	Incomplete            []CleanupStep `json:"incomplete,omitempty"`
	TokenAccessorsRevoked int           `json:"token_accessors_revoked"`
	Policy                string        `json:"policy"`
}

func NewTombstone(now time.Time, released, incomplete []CleanupStep, tokensRevoked int) Tombstone {
	return Tombstone{
		DeletedAt:             now.UTC(),
		Released:              dedupeSteps(released),
		Incomplete:            dedupeSteps(incomplete),
		TokenAccessorsRevoked: tokensRevoked,
		Policy:                TombstonePolicy,
	}
}

func (t Tombstone) Complete() bool {
	if len(t.Incomplete) > 0 {
		return false
	}
	seen := make(map[CleanupStep]bool, len(t.Released))
	for _, step := range t.Released {
		seen[step] = true
	}
	for _, step := range CleanupSteps {
		if !seen[step] {
			return false
		}
	}
	return true
}

func IncompleteCleanup(steps []CleanupStep) string {
	if len(steps) == 0 {
		return ""
	}
	names := make([]string, 0, len(steps))
	for _, step := range dedupeSteps(steps) {
		names = append(names, string(step))
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func (t Tombstone) Sanitized() string {
	if t.Policy != TombstonePolicy {
		return "tombstone does not record the sanitization policy in force"
	}
	if t.DeletedAt.IsZero() {
		return "tombstone has no deletion timestamp"
	}
	if t.TokenAccessorsRevoked < 0 {
		return "tombstone reports a negative token count"
	}
	for _, step := range append(append([]CleanupStep(nil), t.Released...), t.Incomplete...) {
		if err := step.Validate(); err != nil {
			return fmt.Sprintf("tombstone carries the unknown cleanup step %q", string(step))
		}
	}
	return ""
}

func dedupeSteps(steps []CleanupStep) []CleanupStep {
	if len(steps) == 0 {
		return nil
	}
	seen := make(map[CleanupStep]bool, len(steps))
	out := make([]CleanupStep, 0, len(steps))
	for _, step := range steps {
		if seen[step] {
			continue
		}
		seen[step] = true
		out = append(out, step)
	}
	return out
}
