package terraform_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func loadCloudInit(t *testing.T) (string, map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(shippedCloudInit))
	if err != nil {
		t.Fatalf("read cloud-init: %v", err)
	}
	var document map[string]any
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatalf("cloud-init is not valid YAML: %v", err)
	}
	return string(raw), document
}

func lineContaining(t *testing.T, lines []string, substr string) int {
	t.Helper()
	found := -1
	for i, line := range lines {
		if !strings.Contains(line, substr) {
			continue
		}
		if found >= 0 {
			t.Fatalf("cloud-init holds %q on more than one line (%d and %d): the check below needs one", substr, found+1, i+1)
		}
		found = i
	}
	if found < 0 {
		t.Fatalf("cloud-init is missing %q", substr)
	}
	return found
}

func TestCloudInitInstallsNoNixAndBootstrapCarriesTheEnvironment(t *testing.T) {
	t.Parallel()
	document, decoded := loadCloudInit(t)
	lines := strings.Split(document, "\n")

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		for _, banned := range []string{"nixos.org/nix/" + "install", "install." + "determinate", "nix-" + "installer", "nix-install.sh", "/etc/nix/nix.conf"} {
			if strings.Contains(trimmed, banned) {
				t.Fatalf("cloud-init line %d installs or configures Nix inline (%q); scripts/bootstrap.sh owns that: %q", i+1, banned, trimmed)
			}
		}
		if regexp.MustCompile(`(^|[\s;&|(])nix(\s|$)`).MatchString(trimmed) {
			t.Fatalf("cloud-init line %d runs nix; the host has no Nix until the deploy's bootstrap.sh: %q", i+1, trimmed)
		}
	}
	if files, ok := decoded["write_files"].([]any); ok {
		for _, entry := range files {
			if body, ok := entry.(map[string]any); ok && strings.HasPrefix(body["path"].(string), "/etc/nix/") {
				t.Fatalf("cloud-init writes %s; the Nix installer rewrites it, and bootstrap.sh restores it", body["path"])
			}
		}
	}

	tailscale := lineContaining(t, lines, "sh /tmp/tailscale-install.sh")
	exported := regexp.MustCompile(`^(export )?HOME=/root$`)
	homeExportedAt := -1
	for i := 0; i < tailscale; i++ {
		if exported.MatchString(strings.TrimSpace(lines[i])) {
			homeExportedAt = i
			break
		}
	}
	if homeExportedAt < 0 {
		t.Fatalf("cloud-init does not export HOME=/root before line %d (runcmd has no login environment)", tailscale+1)
	}
	if !regexp.MustCompile(`^(export )?USER=root$`).MatchString(strings.TrimSpace(lines[homeExportedAt+1])) {
		t.Fatalf("cloud-init does not export USER=root next to HOME=/root at line %d", homeExportedAt+1)
	}

	script := readRepoBootstrap(t)
	installer := ""
	for _, line := range strings.Split(script, "\n") {
		if strings.Contains(line, `"$tmp/nix-install.sh" --daemon`) && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			installer = line
		}
	}
	if installer == "" {
		t.Fatal("scripts/bootstrap.sh no longer runs the multi-user installer with --daemon")
	}
	for _, want := range []string{`HOME="$HOME"`, `USER="$USER"`} {
		if !strings.Contains(installer, want) {
			t.Fatalf("the bootstrap.sh installer line does not carry %s: %q", want, strings.TrimSpace(installer))
		}
	}
}

const repoBootstrapScript = "../../../../../scripts/bootstrap.sh"

func readRepoBootstrap(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(repoBootstrapScript))
	if err != nil {
		t.Fatalf("read scripts/bootstrap.sh: %v", err)
	}
	return string(raw)
}

func TestCloudInitInstallsAreVerifiedUnderSetE(t *testing.T) {
	t.Parallel()
	document, decoded := loadCloudInit(t)
	lines := strings.Split(document, "\n")

	if !strings.Contains(document, "set -eu\n") {
		t.Fatal("cloud-init does not run the bootstrap under `set -eu`, so a failed step cannot fail the boot")
	}
	block, ok := decoded["runcmd"].([]any)[0].(string)
	if !ok {
		t.Fatal("runcmd is not a block scalar")
	}
	for _, bashOnly := range []string{"pipefail", "[[", "set -o history"} {
		if strings.Contains(block, bashOnly) {
			t.Fatalf("the runcmd block holds the bash-only construct %q, but cloud-init runs it with #!/bin/sh (dash)", bashOnly)
		}
	}
	if !strings.HasPrefix(strings.TrimSpace(block), "set -eu\n") {
		t.Fatalf("the runcmd block does not start with `set -eu`: %q", firstLine(block))
	}

	for i, line := range lines {
		for _, swallow := range []string{"|| true", "|| :", "|| exit 0"} {
			if strings.Contains(line, swallow) {
				t.Fatalf("cloud-init line %d swallows a failure with %q: %q", i+1, swallow, strings.TrimSpace(line))
			}
		}
	}
}

func TestCloudInitHasNoUnconditionalSuccessMessage(t *testing.T) {
	t.Parallel()
	document, decoded := loadCloudInit(t)
	lines := strings.Split(document, "\n")

	if _, ok := decoded["final_message"]; ok {
		t.Fatal("cloud-init sets final_message, which is printed even when runcmd fails: the success report must be the last command of the guarded script")
	}
	if strings.Contains(document, "final_message") {
		t.Fatal("cloud-init mentions final_message; remove the static success report entirely")
	}

	report := lineContaining(t, lines, "bootstrap complete")
	for _, guard := range []string{"systemctl start tailscaled", "snap install aws-cli", "aws --version"} {
		if at := lineContaining(t, lines, guard); report < at {
			t.Fatalf("the success report on line %d prints before %q on line %d", report+1, guard, at+1)
		}
	}

	entry, ok := decoded["runcmd"].([]any)
	if !ok || len(entry) != 1 {
		t.Fatalf("runcmd must be exactly one shell block so `set -e` covers every step, got %d entries", len(entry))
	}
	if _, ok := entry[0].(string); !ok {
		t.Fatalf("runcmd entry must be a block-scalar string, got %T", entry[0])
	}
}

func TestCloudInitHoldsNoSecretOrPrivateKeyMaterial(t *testing.T) {
	t.Parallel()
	document, _ := loadCloudInit(t)

	for _, forbidden := range []string{
		"BEGIN OPENSSH PRIVATE KEY",
		"BEGIN RSA PRIVATE KEY",
		"BEGIN EC PRIVATE KEY",
		"BEGIN PRIVATE KEY",
		"PRIVATE KEY-----",
		"tskey-",
		"--auth-key",
		"--advertise-tags",
		"client_secret",
		"client-secret",
		"aws_secret_access_key",
		"AWS_SECRET_ACCESS_KEY",
		"AWS_ACCESS_KEY_ID",
		"aws_access_key_id",
		"AKIA",
		"fleet-enroll.key",
		"get-parameter",
		"Authorization:",
		"PASSWORD=",
		"PASSWORD:",
		"TOKEN=",
		"SECRET=",
		"Bearer ",
	} {
		if strings.Contains(document, forbidden) {
			t.Fatalf("cloud-init must not contain %q: it is public user data", forbidden)
		}
	}
}

func TestCloudInitKeepsBootstrapStepOrder(t *testing.T) {
	t.Parallel()
	document, _ := loadCloudInit(t)
	lines := strings.Split(document, "\n")

	tailscale := lineContaining(t, lines, "sh /tmp/tailscale-install.sh")
	awscli := lineContaining(t, lines, "snap install aws-cli --classic")

	if !(tailscale < awscli) {
		t.Fatalf("bootstrap step order changed: tailscaled line %d, aws-cli line %d (expected tailscaled < aws-cli)",
			tailscale+1, awscli+1)
	}

	for _, required := range []string{
		"systemctl enable tailscaled",
		"systemctl start tailscaled",
		"/var/run/tailscale/tailscaled.sock",
		"aws --version",
	} {
		if !strings.Contains(document, required) {
			t.Fatalf("cloud-init is missing %q", required)
		}
	}
	if lineContaining(t, lines, "aws --version") < awscli {
		t.Fatal("aws --version runs before snap install aws-cli: the check cannot fail the boot for a missing CLI")
	}
}

func firstLine(block string) string {
	head, _, _ := strings.Cut(strings.TrimSpace(block), "\n")
	return head
}

const bootstrapSentinel = "/var/lib/fleet/bootstrap-complete"

func TestCloudInitWritesTheBootstrapSentinelAsItsFinalStep(t *testing.T) {
	t.Parallel()
	_, decoded := loadCloudInit(t)

	writeFiles, _ := decoded["write_files"].([]any)
	for _, entry := range writeFiles {
		if body, ok := entry.(map[string]any); ok && strings.Contains(body["path"].(string), bootstrapSentinel) {
			t.Fatalf("cloud-init writes the sentinel from write_files: it would exist before any install step ran")
		}
	}
	entries, ok := decoded["runcmd"].([]any)
	if !ok || len(entries) != 1 {
		t.Fatalf("runcmd must stay exactly one shell block, got %d entries", len(entries))
	}
	script, ok := entries[0].(string)
	if !ok {
		t.Fatalf("runcmd entry must be a block-scalar string, got %T", entries[0])
	}
	if !strings.Contains(script, "set -eu") {
		t.Fatal("the bootstrap script does not run under `set -eu`, so a failed step could not stop before the sentinel")
	}

	lines := strings.Split(script, "\n")
	write := -1
	for i, line := range lines {
		if !strings.Contains(line, bootstrapSentinel) {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if write >= 0 {
			t.Fatalf("the sentinel is written on more than one line (%d and %d): one write, one statement of success", write+1, i+1)
		}
		write = i
	}
	if write < 0 {
		t.Fatalf("the bootstrap script never writes the sentinel %s", bootstrapSentinel)
	}
	for i := write + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		t.Fatalf("the sentinel is written on line %d but line %d still runs after it: %q", write+1, i+1, trimmed)
	}

	if !strings.Contains(lines[write], "date") {
		t.Fatalf("the sentinel write is not stamped with a time: %q", strings.TrimSpace(lines[write]))
	}

	for _, step := range []string{
		"loginctl enable-linger ubuntu",
		"systemctl start tailscaled",
		"/var/run/tailscale/tailscaled.sock",
		"snap install aws-cli --classic",
		"aws --version",
	} {
		at := lineContaining(t, lines, step)
		if at > write {
			t.Fatalf("%q on line %d runs after the sentinel on line %d", step, at+1, write+1)
		}
	}

	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "trap") {
			t.Fatalf("cloud-init line %d starts with a trap; a sentinel written on an exit path would claim a failed bootstrap succeeded", i+1)
		}
	}
	for _, swallow := range []string{"|| true", "|| :", "|| exit 0"} {
		if strings.Contains(lines[write], swallow) {
			t.Fatalf("the sentinel write swallows its own failure with %q: %q", swallow, strings.TrimSpace(lines[write]))
		}
	}
}
