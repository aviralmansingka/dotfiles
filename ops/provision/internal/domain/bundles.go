package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const SecretBundleHostPlaceholder = "{host}"

const bundleHostPathPrefix = "bao:" + HostKVPathPrefix + SecretBundleHostPlaceholder + "/"

var bundleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

type SecretBundles map[string]string

func validateSecretBundleTemplate(name, template string) error {
	if !bundleNamePattern.MatchString(name) {
		return fmt.Errorf("secret bundle name %q must match %s", name, bundleNamePattern)
	}
	if strings.TrimSpace(template) == "" {
		return fmt.Errorf("secret bundle %q has an empty path template", name)
	}
	if strings.Count(template, SecretBundleHostPlaceholder) != 1 {
		return fmt.Errorf("secret bundle %q must contain exactly one %s placeholder, so every host gets its own path",
			name, SecretBundleHostPlaceholder)
	}
	if !strings.HasPrefix(template, bundleHostPathPrefix) {
		return fmt.Errorf("secret bundle %q must be a per-host path starting with %q, not a shared path",
			name, bundleHostPathPrefix)
	}
	tail := strings.TrimPrefix(template, bundleHostPathPrefix)
	if strings.TrimSpace(tail) == "" {
		return fmt.Errorf("secret bundle %q needs a path below the host directory", name)
	}
	if strings.Contains(tail, "..") {
		return fmt.Errorf("secret bundle %q must not contain path traversal", name)
	}
	if strings.Contains(tail, SecretBundleHostPlaceholder) {
		return fmt.Errorf("secret bundle %q must name the placeholder once, in the host position", name)
	}
	rendered := strings.ReplaceAll(template, SecretBundleHostPlaceholder, HostRolePrefix+"host-0000")
	if err := ValidateSecretRef(rendered); err != nil {
		return fmt.Errorf("secret bundle %q: %w", name, err)
	}
	return nil
}

func (b SecretBundles) Render(hostID string) ([]string, error) {
	roleName, err := HostRoleName(hostID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(b))
	for name := range b {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, name := range names {
		template := b[name]
		if err := validateSecretBundleTemplate(name, template); err != nil {
			return nil, err
		}
		ref := strings.ReplaceAll(template, SecretBundleHostPlaceholder, roleName)
		if err := ValidateSecretRef(ref); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, nil
}

func (b SecretBundles) clone() SecretBundles {
	if b == nil {
		return nil
	}
	out := make(SecretBundles, len(b))
	for name, template := range b {
		out[name] = template
	}
	return out
}
