package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
)

type CreateHostRequest struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Profile  string `json:"profile"`
	Region   string `json:"region"`
	Size     string `json:"size"`
}

var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$`)

func ValidateIdempotencyKey(key string) error {
	if key == "" {
		return Invalid("Idempotency-Key", "is required")
	}
	if !idempotencyKeyPattern.MatchString(key) {
		return Invalid("Idempotency-Key", "must be 8 to 128 characters of [A-Za-z0-9._:-]")
	}
	return nil
}

func Fingerprint(req CreateHostRequest) (string, error) {
	canonical, err := json.Marshal(struct {
		Provider string `json:"provider"`
		Name     string `json:"name"`
		Profile  string `json:"profile"`
		Region   string `json:"region"`
		Size     string `json:"size"`
	}{req.Provider, req.Name, req.Profile, req.Region, req.Size})
	if err != nil {
		return "", fmt.Errorf("fingerprint request: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}
