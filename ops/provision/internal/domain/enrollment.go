package domain

import (
	"fmt"
	"regexp"
	"strings"
)

const ApprovedTailnetTag = "tag:aws-host"

var tailnetTagPattern = regexp.MustCompile(`^tag:[a-z0-9][a-z0-9-]{0,62}$`)

var deviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func ValidateDeviceID(id string) error {
	if strings.TrimSpace(id) == "" {
		return Invalid("device_id", "is required")
	}
	if !deviceIDPattern.MatchString(id) {
		return Invalid("device_id", "must be a bare alphanumeric identifier")
	}
	return nil
}

func ValidateTailnetTag(tag string) error {
	if !tailnetTagPattern.MatchString(tag) {
		return Invalid("tailnet_tag", "must look like tag:<lowercase-label>")
	}
	return nil
}

func IsApprovedTailnetTag(tag string) bool { return tag == ApprovedTailnetTag }

func ResolveTailnetTag(profile Profile) (string, error) {
	tag := strings.TrimSpace(profile.TailnetTag)
	if tag == "" {
		return "", fmt.Errorf("profile %q declares no tailnet_tag", profile.Name)
	}
	if err := ValidateTailnetTag(tag); err != nil {
		return "", fmt.Errorf("profile %q: %w", profile.Name, err)
	}
	if !IsApprovedTailnetTag(tag) {
		return "", fmt.Errorf("profile %q: tailnet_tag %q is not the approved tag %q", profile.Name, tag, ApprovedTailnetTag)
	}
	return tag, nil
}

const (
	MinAuthKeyExpirySeconds      = 300
	MaxAuthKeyExpirySeconds      = 3600
	ApprovedAuthKeyExpirySeconds = 600
)

type AuthKeyPolicy struct {
	Reusable      bool `json:"reusable"`
	Ephemeral     bool `json:"ephemeral"`
	Preauthorized bool `json:"preauthorized"`
	ExpirySeconds int  `json:"expiry_seconds"`
}

func ApprovedAuthKeyPolicy() AuthKeyPolicy {
	return AuthKeyPolicy{
		Reusable:      false,
		Ephemeral:     false,
		Preauthorized: true,
		ExpirySeconds: ApprovedAuthKeyExpirySeconds,
	}
}

func (p AuthKeyPolicy) Validate() error {
	if p.Reusable {
		return fmt.Errorf("auth key policy: reusable keys are refused: an enrollment key registers exactly one node")
	}
	if p.Ephemeral {
		return fmt.Errorf("auth key policy: ephemeral keys are refused: node removal is an explicit S07 step, not an expiry side effect")
	}
	if !p.Preauthorized {
		return fmt.Errorf("auth key policy: preauthorized must be true: unattended enrollment cannot wait for console approval")
	}
	if p.ExpirySeconds < MinAuthKeyExpirySeconds || p.ExpirySeconds > MaxAuthKeyExpirySeconds {
		return fmt.Errorf("auth key policy: expiry_seconds must be within [%d, %d], got %d",
			MinAuthKeyExpirySeconds, MaxAuthKeyExpirySeconds, p.ExpirySeconds)
	}
	return nil
}

type EnrollmentPlan struct {
	Tag       string        `json:"tag"`
	KeyPolicy AuthKeyPolicy `json:"key_policy"`
}

func ResolveEnrollment(profile Profile, clientTags []string) (EnrollmentPlan, error) {
	for _, tag := range clientTags {
		if strings.TrimSpace(tag) != "" {
			return EnrollmentPlan{}, Invalid("tailnet_tag",
				"is resolved server-side from the approved profile; a client cannot select a tag")
		}
	}
	tag, err := ResolveTailnetTag(profile)
	if err != nil {
		return EnrollmentPlan{}, err
	}
	policy := ApprovedAuthKeyPolicy()
	if err := policy.Validate(); err != nil {
		return EnrollmentPlan{}, err
	}
	return EnrollmentPlan{Tag: tag, KeyPolicy: policy}, nil
}

var instanceIDPattern = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)

func ValidateInstanceID(id string) error {
	if !instanceIDPattern.MatchString(id) {
		return Invalid("instance_id", "must be an EC2 instance id such as i-0123456789abcdef0")
	}
	return nil
}

var secretRefPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,15}:[A-Za-z0-9][A-Za-z0-9/_.-]{0,191}$`)

func ValidateSecretRef(ref string) error {
	if !secretRefPattern.MatchString(ref) {
		return Invalid("secret_ref", "must be a scheme:path reference such as bao:secret/data/hosts/rex/tailscale")
	}
	if strings.Contains(ref, "..") {
		return Invalid("secret_ref", "must not contain path traversal")
	}
	return nil
}
