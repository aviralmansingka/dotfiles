package ssm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type DeployConfig struct {
	Runner            ports.SSMRunner
	Agent             ports.SSMAgentProbe
	Logger            ports.Logger
	Account           string
	Home              string
	DeployedRoot      string
	ServeDeadline     time.Duration
	PollInterval      time.Duration
	CommandTimeout    time.Duration
	ActivationTimeout time.Duration
	Wait              func(ctx context.Context, d time.Duration) error
}

const (
	DefaultServeDeadline     = 5 * time.Minute
	DefaultServePollInterval = 5 * time.Second
)

type Deployer struct {
	cfg  DeployConfig
	host profileHost
}

var _ ports.ProfileDeployer = (*Deployer)(nil)

func NewDeployer(cfg DeployConfig) (*Deployer, error) {
	switch {
	case cfg.Runner == nil:
		return nil, errNoTransport
	case cfg.Agent == nil:
		return nil, errors.New("ssm: agent probe is required: the deploy gates on the host's SSM agent")
	}
	host, err := resolveProfileHost(cfg.Account, cfg.Home, cfg.DeployedRoot)
	if err != nil {
		return nil, err
	}
	if cfg.ServeDeadline <= 0 {
		cfg.ServeDeadline = DefaultServeDeadline
	}
	if cfg.ServeDeadline > 30*time.Minute {
		return nil, errors.New("ssm: serve deadline must be at most 30 minutes")
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = DefaultServePollInterval
	}
	if cfg.CommandTimeout <= 0 {
		cfg.CommandTimeout = DefaultDeployCommandTimeout
	}
	if cfg.ActivationTimeout <= 0 {
		cfg.ActivationTimeout = time.Duration(DeployCommandTimeoutSeconds) * time.Second
	}
	if cfg.Wait == nil {
		cfg.Wait = waitFor
	}
	return &Deployer{cfg: cfg, host: host}, nil
}

func (d *Deployer) DeployProfile(ctx context.Context, req ports.DeployRequest) (ports.DeployResult, error) {
	if err := d.validate(req); err != nil {
		return ports.DeployResult{}, err
	}

	agent, err := d.cfg.Agent.AwaitRegistration(ctx, req.InstanceID)
	if err != nil {
		return ports.DeployResult{}, fmt.Errorf("deploy profile to %s: %w", req.InstanceID, err)
	}
	logInfo(d.cfg.Logger, "host.deploy.agent_online",
		"host_id", req.HostID,
		"instance_id", agent.InstanceID,
		"ping_status", agent.PingStatus,
	)

	pinned, _ := domain.PinnedFlakeRevision(req.FlakeRef)

	recorded, err := d.activatedRexPath(ctx, req, pinned)
	if err != nil {
		return ports.DeployResult{}, err
	}
	if recorded == "" {
		if err := d.activate(ctx, req, pinned); err != nil {
			return ports.DeployResult{}, err
		}
	}

	revision, err := d.resolveRevision(ctx, req)
	if err != nil {
		return ports.DeployResult{}, err
	}
	if revision != pinned {
		return ports.DeployResult{}, fmt.Errorf(
			"resolve the flake revision on %s: the host resolved %s, but the reference pins %s; refusing to record a revision that was not the one activated",
			req.InstanceID, shortRevision(revision), shortRevision(pinned))
	}

	if recorded != "" {
		logInfo(d.cfg.Logger, "host.deploy.adopted",
			"host_id", req.HostID,
			"flake_revision", shortRevision(revision),
			"rex_path", recorded,
			"reason", "the host already records this revision as activated; a retry does not switch it again",
		)
	} else {
		rexPath, err := d.rexPath(ctx, req)
		if err != nil {
			return ports.DeployResult{}, err
		}
		if err := d.recordDeployment(ctx, req, revision, rexPath); err != nil {
			return ports.DeployResult{}, err
		}
	}

	if err := d.grantOperator(ctx, req); err != nil {
		return ports.DeployResult{}, err
	}
	if err := d.restartServe(ctx, req); err != nil {
		return ports.DeployResult{}, err
	}
	url, err := d.awaitServe(ctx, req)
	if err != nil {
		return ports.DeployResult{}, err
	}
	logInfo(d.cfg.Logger, "host.deployed",
		"host_id", req.HostID,
		"flake_revision", shortRevision(revision),
		"rex_url", url,
	)
	return ports.DeployResult{FlakeRevision: revision, RexURL: url}, nil
}

func (d *Deployer) validate(req ports.DeployRequest) error {
	if strings.TrimSpace(req.HostID) == "" {
		return missingSetting("host_id", "is required")
	}
	if err := domain.ValidateHostName(req.Name); err != nil {
		return err
	}
	if strings.TrimSpace(req.Profile) == "" {
		return missingSetting("profile", "is required: the approved profile names the endpoint this deploys")
	}
	if strings.TrimSpace(req.InstanceID) == "" {
		return missingSetting("instance_id",
			"is required: every control-plane call is addressed to an instance, and this service has no other transport")
	}
	if err := domain.ValidateInstanceID(req.InstanceID); err != nil {
		return err
	}
	if err := domain.ValidateRemoteFlakeRef(req.FlakeRef); err != nil {
		return err
	}
	pinned, ok := domain.PinnedFlakeRevision(req.FlakeRef)
	if !ok {
		return missingSetting("flake_ref", "pins no revision")
	}
	if _, err := bootstrapScriptURL(req.FlakeRef, pinned); err != nil {
		return err
	}
	return nil
}

func (d *Deployer) call(req ports.DeployRequest, step string, timeout time.Duration) remote {
	return remote{
		runner:     d.cfg.Runner,
		instanceID: req.InstanceID,
		comment:    req.InstanceID + ":" + step,
		timeout:    timeout,
	}
}

func (d *Deployer) asAccount(argv command) command {
	prefix := command{"runuser", "-u", d.host.account, "--", "env",
		"HOME=" + d.host.home,
		"USER=" + d.host.account,
		"LOGNAME=" + d.host.account,
	}
	return append(prefix, argv...)
}

type flakeMetadata struct {
	Revision string `json:"revision"`
	Locked   struct {
		Rev string `json:"rev"`
	} `json:"locked"`
}

func (m flakeMetadata) rev() string {
	if m.Revision != "" {
		return m.Revision
	}
	return m.Locked.Rev
}

func (d *Deployer) resolveRevision(ctx context.Context, req ports.DeployRequest) (string, error) {
	argv := d.asAccount(command{"nix", "flake", "metadata", "--json", req.FlakeRef})
	result, err := d.call(req, "flake-metadata", d.cfg.CommandTimeout).run(ctx, argv)
	if err != nil {
		return "", fmt.Errorf("resolve the flake revision on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("resolve the flake revision", result); err != nil {
		return "", err
	}
	var metadata flakeMetadata
	if err := json.Unmarshal([]byte(result.Stdout), &metadata); err != nil {
		return "", fmt.Errorf("resolve the flake revision on %s: the host did not report flake metadata: %w",
			req.InstanceID, err)
	}
	revision := metadata.rev()
	if revision == "" {
		return "", fmt.Errorf("resolve the flake revision on %s: %q resolved to no commit; a deploy records an immutable revision",
			req.InstanceID, req.FlakeRef)
	}
	if err := validateRevision(revision); err != nil {
		return "", err
	}
	return revision, nil
}

func (d *Deployer) activatedRexPath(ctx context.Context, req ports.DeployRequest, revision string) (string, error) {
	result, err := d.call(req, "recorded-deploy", d.cfg.CommandTimeout).run(ctx, command{"readlink", "-f", d.host.marker(revision)})
	if err != nil {
		return "", fmt.Errorf("read the deployment record on %s: %w", req.InstanceID, err)
	}
	if result.ExitCode != 0 {
		return "", nil
	}
	recorded := strings.TrimSpace(result.Stdout)
	if !strings.HasPrefix(recorded, nixStorePrefix) {
		return "", nil
	}
	result, err = d.call(req, "recorded-deploy", d.cfg.CommandTimeout).run(ctx, command{"readlink", "-f", d.host.rexLink()})
	if err != nil {
		return "", fmt.Errorf("resolve the rex binary on %s: %w", req.InstanceID, err)
	}
	if result.ExitCode != 0 || strings.TrimSpace(result.Stdout) != recorded {
		return "", nil
	}
	return recorded, nil
}

func (d *Deployer) activate(ctx context.Context, req ports.DeployRequest, pinned string) error {
	target := req.FlakeRef
	url, err := bootstrapScriptURL(target, pinned)
	if err != nil {
		return err
	}
	script := bootstrapScript(pinned)
	mkdir := command{"install", "-d", "-m", "0755", DefaultBootstrapScriptDir}
	result, err := d.call(req, "bootstrap-dir", d.cfg.CommandTimeout).run(ctx, mkdir)
	if err != nil {
		return fmt.Errorf("create the bootstrap directory on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("create the bootstrap directory", result); err != nil {
		return err
	}
	fetch := command{"curl", "-fsSL", "--proto", "=https", "-o", script, url}
	result, err = d.call(req, "fetch-bootstrap", d.cfg.CommandTimeout).run(ctx, fetch)
	if err != nil {
		return fmt.Errorf("fetch scripts/bootstrap.sh at %s on %s: %w", shortRevision(pinned), req.InstanceID, err)
	}
	if err := succeeded("fetch scripts/bootstrap.sh at the pinned revision", result); err != nil {
		return err
	}

	argv := d.asAccount(command{"sh", script, HostBootstrapProfile, target})
	logInfo(d.cfg.Logger, "host.deploy.activating",
		"host_id", req.HostID,
		"flake_ref", req.FlakeRef,
		"bootstrap_profile", HostBootstrapProfile,
		"flake_revision", shortRevision(pinned),
		"account", d.host.account,
	)
	result, err = d.call(req, "activate", d.cfg.ActivationTimeout).run(ctx, argv)
	if err != nil {
		return fmt.Errorf("activate the profile on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("activate the profile", result); err != nil {
		return err
	}
	return nil
}

func (d *Deployer) rexPath(ctx context.Context, req ports.DeployRequest) (string, error) {
	result, err := d.call(req, "rex-path", d.cfg.CommandTimeout).run(ctx, command{"readlink", "-f", d.host.rexLink()})
	if err != nil {
		return "", fmt.Errorf("read the rex binary path on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("read the rex binary path", result); err != nil {
		return "", err
	}
	path := strings.TrimSpace(result.Stdout)
	if !strings.HasPrefix(path, nixStorePrefix) {
		return "", fmt.Errorf("the profile switched on %s but %s does not resolve into %s",
			req.InstanceID, d.host.rexLink(), nixStorePrefix)
	}
	return path, nil
}

func (d *Deployer) recordDeployment(ctx context.Context, req ports.DeployRequest, revision, rexPath string) error {
	mkdir := command{"mkdir", "-p", d.host.deployedRoot}
	result, err := d.call(req, "record-deploy", d.cfg.CommandTimeout).run(ctx, mkdir)
	if err != nil {
		return fmt.Errorf("record the deployment on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("record the deployment", result); err != nil {
		return err
	}
	link := command{"ln", "-sfn", rexPath, d.host.marker(revision)}
	result, err = d.call(req, "record-deploy", d.cfg.CommandTimeout).run(ctx, link)
	if err != nil {
		return fmt.Errorf("record the deployment on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("record the deployment", result); err != nil {
		return err
	}
	logInfo(d.cfg.Logger, "host.deploy.recorded",
		"host_id", req.HostID,
		"flake_revision", shortRevision(revision),
		"rex_path", rexPath,
	)
	return nil
}

func (d *Deployer) grantOperator(ctx context.Context, req ports.DeployRequest) error {
	argv := command{"tailscale", "set", "--operator=" + d.host.account}
	result, err := d.call(req, "operator-grant", d.cfg.CommandTimeout).run(ctx, argv)
	if err != nil {
		return fmt.Errorf("grant the tailscaled operator role on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("grant the tailscaled operator role", result); err != nil {
		return err
	}
	return nil
}

func (d *Deployer) restartServe(ctx context.Context, req ports.DeployRequest) error {
	steps := []struct {
		name string
		argv command
	}{
		{"serve-daemon-reload", command{"systemctl", "--user", "-M", d.host.machine(), "daemon-reload"}},
		{"serve-enable", command{"systemctl", "--user", "-M", d.host.machine(), "enable", rexServeUnit}},
		{"serve-restart", command{"systemctl", "--user", "-M", d.host.machine(), "restart", rexServeUnit}},
	}
	for _, step := range steps {
		result, err := d.call(req, step.name, d.cfg.CommandTimeout).run(ctx, step.argv)
		if err != nil {
			return fmt.Errorf("publish rex through tailscale serve on %s: %w", req.InstanceID, err)
		}
		if err := succeeded("publish rex through tailscale serve", result); err != nil {
			return err
		}
	}
	return nil
}

func (d *Deployer) awaitServe(ctx context.Context, req ports.DeployRequest) (string, error) {
	deadline := time.Now().Add(d.cfg.ServeDeadline)
	argv := command{"systemctl", "--user", "-M", d.host.machine(), "is-active", rexServeUnit}
	last := "unknown"
	for {
		result, err := d.call(req, "serve-poll", d.cfg.CommandTimeout).run(ctx, argv)
		if err != nil {
			return "", fmt.Errorf("poll rex-serve on %s: %w", req.InstanceID, err)
		}
		last = strings.TrimSpace(result.Stdout)
		if last == stateActive {
			break
		}
		if !time.Now().Before(deadline) {
			return "", fmt.Errorf(
				"rex-serve on %s did not become active within %s (last state: %q); the account needs the tailscaled operator grant and the Serve mapping defaults to %s",
				req.InstanceID, d.cfg.ServeDeadline, last, rexListenAddress)
		}
		if err := d.cfg.Wait(ctx, d.cfg.PollInterval); err != nil {
			return "", fmt.Errorf("wait for rex-serve on %s: %w", req.InstanceID, err)
		}
	}
	status, err := d.call(req, "serve-status", d.cfg.CommandTimeout).run(ctx, command{"tailscale", "serve", "status"})
	if err != nil {
		return "", fmt.Errorf("read the serve status on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("read the serve status", status); err != nil {
		return "", err
	}
	url, _, ok := parseServeStatus(status.Stdout)
	if !ok {
		return "", fmt.Errorf(
			"rex-serve on %s reports active but tailscale serve publishes no HTTPS address; the mapping is %s",
			req.InstanceID, rexListenAddress)
	}
	return url, nil
}

const stateActive = "active"
