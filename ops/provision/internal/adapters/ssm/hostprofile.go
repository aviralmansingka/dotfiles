package ssm

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const (
	DefaultDeployAccount = "ubuntu"

	DefaultDeployedRoot = "/var/lib/fleet-profile"

	nixStorePrefix = "/nix/store/"

	rexBinary = "rex"

	rexServeUnit = "rex-serve"
	rexUserUnit  = "rex"

	servePort        = "443"
	rexListenAddress = "127.0.0.1:7297"

	DefaultDeployCommandTimeout = 5 * time.Minute

	DeployCommandTimeoutSeconds = 2700
)

const HostBootstrapProfile = "fleet"

const DefaultBootstrapScriptDir = "/var/lib/fleet/bootstrap"

const bootstrapScriptRepoPath = "scripts/bootstrap.sh"

const rawGitHubPrefix = "https://raw.githubusercontent.com/"

var githubRepoPart = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func bootstrapScriptURL(target, revision string) (string, error) {
	location, _, _ := strings.Cut(target, "?")
	var owner, repo string
	switch {
	case strings.HasPrefix(location, "git+https://github.com/"):
		parts := strings.Split(strings.TrimPrefix(location, "git+https://github.com/"), "/")
		if len(parts) != 2 {
			return "", fmt.Errorf("ssm: %q is not a github repository location", target)
		}
		owner, repo = parts[0], strings.TrimSuffix(parts[1], ".git")
	case strings.HasPrefix(location, "github:"):
		parts := strings.Split(strings.TrimPrefix(location, "github:"), "/")
		if len(parts) < 2 || len(parts) > 3 {
			return "", fmt.Errorf("ssm: %q is not a github repository location", target)
		}
		owner, repo = parts[0], parts[1]
	default:
		return "", fmt.Errorf(
			"ssm: the deploy fetches scripts/bootstrap.sh from github at the pinned revision, and %q is not a github location", target)
	}
	if !githubRepoPart.MatchString(owner) || !githubRepoPart.MatchString(repo) {
		return "", fmt.Errorf("ssm: %q is not a github repository location", target)
	}
	return rawGitHubPrefix + owner + "/" + repo + "/" + revision + "/" + bootstrapScriptRepoPath, nil
}

func bootstrapScript(revision string) string {
	return DefaultBootstrapScriptDir + "/" + revision + ".sh"
}

type profileHost struct {
	account      string
	home         string
	deployedRoot string
}

func (h profileHost) machine() string { return h.account + "@.host" }

func (h profileHost) rexLink() string { return h.home + "/.nix-profile/bin/" + rexBinary }

func (h profileHost) marker(revision string) string { return h.deployedRoot + "/" + revision }

func (h profileHost) configLinks() []string {
	return []string{
		h.home + "/.config/rex/init.lua",
		h.home + "/.config/rex/missions.lua",
		h.home + "/.config/rex/notify-ntfy.lua",
	}
}

func resolveProfileHost(account, home, deployedRoot string) (profileHost, error) {
	if account == "" {
		account = DefaultDeployAccount
	}
	if home == "" {
		home = "/home/" + account
	}
	if deployedRoot == "" {
		deployedRoot = DefaultDeployedRoot
	}
	for _, path := range []string{account, home, deployedRoot} {
		if err := validateArg(path); err != nil {
			return profileHost{}, fmt.Errorf("ssm: profile host setting: %w", err)
		}
	}
	return profileHost{account: account, home: home, deployedRoot: deployedRoot}, nil
}

type remote struct {
	runner     ports.SSMRunner
	instanceID string
	comment    string
	timeout    time.Duration
}

func (r remote) run(ctx context.Context, argv command) (ports.SSMRunResult, error) {
	script, err := argv.render()
	if err != nil {
		return ports.SSMRunResult{}, err
	}
	callCtx := ctx
	if r.timeout > 0 {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, r.timeout)
		defer cancel()
	}
	result, err := r.runner.RunCommand(callCtx, ports.SSMRunRequest{
		InstanceID: r.instanceID,
		Comment:    r.comment,
		Command:    script,
	})
	if err != nil {
		return ports.SSMRunResult{}, err
	}
	if result.InstanceID != r.instanceID {
		return ports.SSMRunResult{}, fmt.Errorf(
			"ssm: reply names instance %q, not %q; refusing a reply that belongs to another host",
			result.InstanceID, r.instanceID)
	}
	if result.Comment != r.comment {
		return ports.SSMRunResult{}, fmt.Errorf(
			"ssm: reply correlation comment %q does not match %q", result.Comment, r.comment)
	}
	return result, nil
}

func succeeded(step string, result ports.SSMRunResult) error {
	if result.ExitCode == 0 && strings.EqualFold(result.Status, statusSuccess) {
		return nil
	}
	return fmt.Errorf("%s did not succeed (status %q, exit %d): %s",
		step, result.Status, result.ExitCode, domain.SanitizeMessage(result.Stderr))
}

var revisionPattern = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

func shortRevision(revision string) string {
	const abbreviated = 12
	if len(revision) <= abbreviated {
		return revision
	}
	return revision[:abbreviated]
}

func validateRevision(revision string) error {
	if !revisionPattern.MatchString(revision) {
		return domain.Invalid("flake_revision",
			fmt.Sprintf("%q is not a commit hash; a deployed revision must be lowercase hex", revision))
	}
	return nil
}

func logInfo(logger ports.Logger, msg string, kv ...any) {
	if logger == nil {
		return
	}
	logger.Info(msg, kv...)
}

func missingSetting(field, why string) error {
	return domain.Invalid(field, why)
}

var errNoTransport = errors.New("ssm: no run-command transport configured")
