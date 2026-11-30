package terraform_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// These tests guard the live-run defect of 2026-11-09: cloud-init runs `runcmd`
// with `/bin/sh` and no login environment, so HOME is unset, the upstream Nix
// installer aborted with `$HOME is not set`, the failure was swallowed by a list
// of independent runcmd entries, and a static `final_message` printed "bootstrap
// complete" over a host with no Nix.
//
// Everything here reads the tracked document. Nothing runs cloud-init, nothing
// contacts AWS, and nothing needs a credential.

// loadCloudInit reads the shipped document and returns its text plus the decoded
// top-level mapping, so a test can ask both textual and structural questions.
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

// lineContaining returns the index of the single line holding substr, and fails
// when the substring is absent or ambiguous.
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

// TestCloudInitNixInstallRunsWithExplicitHome is the regression test for the
// observed failure: the installer must be invoked with HOME (and USER) set, both
// in the shell that reaches it and on the invocation line itself.
func TestCloudInitNixInstallRunsWithExplicitHome(t *testing.T) {
	t.Parallel()
	document, _ := loadCloudInit(t)
	lines := strings.Split(document, "\n")

	installer := lineContaining(t, lines, "sh /tmp/nix-install.sh")

	// The environment is exported before the installer runs, so every step below
	// it (and any step added later) inherits it.
	exported := regexp.MustCompile(`^(export )?HOME=/root$`)
	homeExportedAt := -1
	for i := 0; i < installer; i++ {
		if exported.MatchString(strings.TrimSpace(lines[i])) {
			homeExportedAt = i
			break
		}
	}
	if homeExportedAt < 0 {
		t.Fatalf("cloud-init does not export HOME=/root before line %d (the Nix installer runs with no login environment and aborts with `$HOME is not set`)", installer+1)
	}
	if !regexp.MustCompile(`^(export )?USER=root$`).MatchString(strings.TrimSpace(lines[homeExportedAt+1])) &&
		!regexp.MustCompile(`^(export )?USER=root$`).MatchString(strings.TrimSpace(lines[homeExportedAt+2])) {
		t.Fatalf("cloud-init does not export USER=root next to HOME=/root at line %d", homeExportedAt+1)
	}

	// And on the invocation line itself: the installer is the step that reads it,
	// so splitting these steps again must not silently drop the environment.
	if !strings.Contains(lines[installer], "HOME=/root") {
		t.Fatalf("the Nix installer line does not carry HOME=...: %q", strings.TrimSpace(lines[installer]))
	}
	if !strings.Contains(lines[installer], "USER=root") {
		t.Fatalf("the Nix installer line does not carry USER=...: %q", strings.TrimSpace(lines[installer]))
	}

	// Multi-user (daemon) mode is unchanged.
	if !strings.Contains(lines[installer], "--daemon") {
		t.Fatalf("the Nix installer lost --daemon (the host needs the multi-user daemon): %q", strings.TrimSpace(lines[installer]))
	}
}

// TestCloudInitNixInstallIsVerifiedAfterInstall proves a Nix install that did not
// deliver a client fails the boot instead of leaving a host that reports healthy.
func TestCloudInitNixInstallIsVerifiedAfterInstall(t *testing.T) {
	t.Parallel()
	document, decoded := loadCloudInit(t)
	lines := strings.Split(document, "\n")

	installer := lineContaining(t, lines, "sh /tmp/nix-install.sh")
	presence := lineContaining(t, lines, "command -v nix")
	version := lineContaining(t, lines, "nix --version")
	if presence < installer {
		t.Fatalf("`command -v nix` is on line %d, before the installer on line %d: it cannot verify anything", presence+1, installer+1)
	}
	if version < installer {
		t.Fatalf("`nix --version` is on line %d, before the installer on line %d: it cannot verify anything", version+1, installer+1)
	}

	// With `set -e` in force, a failing check ends the boot. Without it the check
	// is decoration, which is exactly how the original failure was hidden.
	if !strings.Contains(document, "set -eu\n") {
		t.Fatal("cloud-init does not run the bootstrap under `set -eu`, so a failed step cannot fail the boot")
	}
	// The block is run by cloud-init with `#!/bin/sh`, which is dash on Ubuntu:
	// `set -o pipefail` is a bash option there and dash exits 2 before the block's
	// first real line. The first live host booted exactly that way — cloud-init
	// status "error", `runcmd: 2: set: Illegal option -o pipefail`, no nix, no
	// tailscaled, no aws cli — so the block itself is asserted, not the document.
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

	// A swallowed failure (`|| true`, `; exit 0`) is the same defect wearing a
	// different hat.
	for i, line := range lines {
		for _, swallow := range []string{"|| true", "|| :", "|| exit 0"} {
			if strings.Contains(line, swallow) {
				t.Fatalf("cloud-init line %d swallows a failure with %q: %q", i+1, swallow, strings.TrimSpace(line))
			}
		}
	}
}

// TestCloudInitHasNoUnconditionalSuccessMessage is the other half of the live
// defect: `final_message` prints whether or not the runcmd block succeeded, so the
// success report has to live inside the guarded script, after the checks.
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

	// The success report exists, but only as the final line of the bootstrap: it
	// is reached only after every check above passed.
	report := lineContaining(t, lines, "bootstrap complete")
	for _, guard := range []string{"command -v nix", "nix --version", "snap install aws-cli"} {
		if at := lineContaining(t, lines, guard); report < at {
			t.Fatalf("the success report on line %d prints before %q on line %d", report+1, guard, at+1)
		}
	}

	// One runcmd shell, so `set -euo pipefail` covers every step. A list of
	// independent entries is what let the installer failure be swallowed.
	entry, ok := decoded["runcmd"].([]any)
	if !ok || len(entry) != 1 {
		t.Fatalf("runcmd must be exactly one shell block so `set -e` covers every step, got %d entries", len(entry))
	}
	if _, ok := entry[0].(string); !ok {
		t.Fatalf("runcmd entry must be a block-scalar string, got %T", entry[0])
	}
}

// TestCloudInitHoldsNoSecretOrPrivateKeyMaterial keeps the document public: it is
// passed as EC2 user data, it is visible in instance metadata, and it is read
// into a Terraform run directory per host.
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

// TestCloudInitKeepsBootstrapStepOrder pins the order the reviewed bootstrap has:
// Nix, then the tailscaled unit, then the AWS CLI the enrollment script needs.
func TestCloudInitKeepsBootstrapStepOrder(t *testing.T) {
	t.Parallel()
	document, _ := loadCloudInit(t)
	lines := strings.Split(document, "\n")

	nix := lineContaining(t, lines, "sh /tmp/nix-install.sh")
	tailscale := lineContaining(t, lines, "sh /tmp/tailscale-install.sh")
	awscli := lineContaining(t, lines, "snap install aws-cli --classic")

	if !(nix < tailscale && tailscale < awscli) {
		t.Fatalf("bootstrap step order changed: nix line %d, tailscaled line %d, aws-cli line %d (expected nix < tailscaled < aws-cli)",
			nix+1, tailscale+1, awscli+1)
	}

	// The tailscaled step still ends with the socket readiness probe, and the CLI
	// is still verified after it is installed.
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

// TestCloudInitRestoresExperimentalFeaturesAfterTheInstaller is the regression
// test for the live-run defect of 2026-11-26: write_files puts the feature set
// into /etc/nix/nix.conf before runcmd, the upstream installer rewrites that same
// file with only `build-users-group`, and the worker's `nix flake metadata` then
// died with `experimental Nix feature 'nix-command' is disabled`. The bootstrap
// has to re-assert the setting after the installer, once, and prove it locally.
func TestCloudInitRestoresExperimentalFeaturesAfterTheInstaller(t *testing.T) {
	t.Parallel()
	document, _ := loadCloudInit(t)
	lines := strings.Split(document, "\n")

	installer := lineContaining(t, lines, "sh /tmp/nix-install.sh")
	restore := lineContaining(t, lines, ">> /etc/nix/nix.conf")
	if restore < installer {
		t.Fatalf("the feature restore is on line %d, before the installer on line %d: the installer rewrites the file after it", restore+1, installer+1)
	}

	// A blind append breaks a file the installer did preserve, because a duplicate
	// scalar setting is itself a Nix error. The guard is the correctness property.
	if !strings.Contains(lines[restore-1], "grep -q") {
		t.Fatalf("the feature restore on line %d is not guarded by a grep: a preserved nix.conf would gain a duplicate scalar setting", restore+1)
	}

	// The proof reads no network: without the feature, `nix eval` does not run at
	// all, so this line fails the boot for exactly the defect it guards.
	proof := lineContaining(t, lines, "nix eval --expr 1 --json")
	if proof < restore {
		t.Fatalf("the eval proof is on line %d, before the restore on line %d: it cannot prove the restored setting", proof+1, restore+1)
	}
	if !strings.Contains(document, "set -eu\n") {
		t.Fatal("cloud-init does not run the bootstrap under `set -eu`, so a failed feature restore cannot fail the boot")
	}
}

// firstLine is the leading line of a block, for a failure message that names it.
func firstLine(block string) string {
	head, _, _ := strings.Cut(strings.TrimSpace(block), "\n")
	return head
}

// bootstrapSentinel is the file the host writes as the last step of a complete
// bootstrap. The control plane waits for this path, not for the SSM agent's ping
// status: the agent registers about 25 seconds into a boot, while the ubuntu
// archive, the Nix installer, tailscaled, and the AWS CLI need minutes.
const bootstrapSentinel = "/var/lib/fleet/bootstrap-complete"

// TestCloudInitWritesTheBootstrapSentinelAsItsFinalStep is the regression test for
// the live run of 2026-11-30 (instance i-009f93451e0250269). The enrollment key was
// pushed at 28-44 s because the gate looked at PingStatus == Online, while the
// host's bootstrap did not finish until ~196 s, so the delivery script died on
// `_script.sh: 20: aws: not found` and exited 127.
//
// The sentinel is the host's own statement that every install step succeeded. It
// must be written by the guarded script, as the last thing the script does, and it
// must be impossible for a failed bootstrap to leave one behind.
func TestCloudInitWritesTheBootstrapSentinelAsItsFinalStep(t *testing.T) {
	t.Parallel()
	_, decoded := loadCloudInit(t)

	// 1. The write belongs to the one guarded runcmd shell. `write_files` runs
	// before runcmd and cannot prove anything, so a sentinel written there would be
	// created even for a bootstrap that fails afterwards.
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

	// 2. Exactly one line writes it, and it is the last thing the script does.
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

	// 3. It carries a timestamp, so a stale sentinel is distinguishable from a
	// fresh one, and it is verified after it is written: a full disk fails the boot
	// here rather than at the next host that waits for it.
	if !strings.Contains(lines[write], "date") {
		t.Fatalf("the sentinel write is not stamped with a time: %q", strings.TrimSpace(lines[write]))
	}

	// 4. Every step that has to succeed comes first.
	for _, step := range []string{
		"sh /tmp/nix-install.sh",
		"nix eval --expr 1 --json",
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

	// 5. No trap or cleanup path may create it, and the write may not swallow its
	// own failure.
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
