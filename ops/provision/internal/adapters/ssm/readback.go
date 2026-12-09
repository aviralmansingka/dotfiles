package ssm

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const (
	FactRexInStore     = "rex_resolves_to_nix_store"
	FactUserUnitActive = "rex_user_unit_active"
	FactServeMapping   = "tailscale_serve_maps_" + servePort + "_to_" + rexListenAddress
	FactProfileLinks   = "rex_config_links_present"
	FactLinger         = "linger_enabled"

	maxRecordedRevisions = 5
)

type ReadbackConfig struct {
	Runner         ports.SSMRunner
	Logger         ports.Logger
	Account        string
	Home           string
	DeployedRoot   string
	CommandTimeout time.Duration
}

type Reader struct {
	cfg  ReadbackConfig
	host profileHost
}

var _ ports.ProfileReadback = (*Reader)(nil)

func NewReader(cfg ReadbackConfig) (*Reader, error) {
	if cfg.Runner == nil {
		return nil, errNoTransport
	}
	host, err := resolveProfileHost(cfg.Account, cfg.Home, cfg.DeployedRoot)
	if err != nil {
		return nil, err
	}
	if cfg.CommandTimeout <= 0 {
		cfg.CommandTimeout = DefaultDeployCommandTimeout
	}
	return &Reader{cfg: cfg, host: host}, nil
}

func (r *Reader) ReadBackProfile(ctx context.Context, req ports.ReadbackRequest) (ports.ReadbackResult, error) {
	if err := r.validate(req); err != nil {
		return ports.ReadbackResult{}, err
	}
	facts := make([]string, 0, 5)

	revision, rexPath, err := r.rexInStore(ctx, req)
	if err != nil {
		return ports.ReadbackResult{}, err
	}
	facts = append(facts, FactRexInStore)

	if err := r.userUnitActive(ctx, req); err != nil {
		return ports.ReadbackResult{}, err
	}
	facts = append(facts, FactUserUnitActive)

	url, err := r.serveMapping(ctx, req)
	if err != nil {
		return ports.ReadbackResult{}, err
	}
	facts = append(facts, FactServeMapping)

	if err := r.configLinks(ctx, req); err != nil {
		return ports.ReadbackResult{}, err
	}
	facts = append(facts, FactProfileLinks)

	if err := r.linger(ctx, req); err != nil {
		return ports.ReadbackResult{}, err
	}
	facts = append(facts, FactLinger)

	logInfo(r.cfg.Logger, "host.profile.verified",
		"host_id", req.HostID,
		"flake_revision", shortRevision(revision),
		"rex_path", rexPath,
		"rex_url", url,
		"facts", strings.Join(facts, ","),
	)
	return ports.ReadbackResult{
		FlakeRevision: revision,
		RexURL:        url,
		RexPath:       rexPath,
		Facts:         facts,
	}, nil
}

func (r *Reader) validate(req ports.ReadbackRequest) error {
	if strings.TrimSpace(req.HostID) == "" {
		return missingSetting("host_id", "is required")
	}
	if err := domain.ValidateHostName(req.Name); err != nil {
		return err
	}
	if strings.TrimSpace(req.InstanceID) == "" {
		return missingSetting("instance_id",
			"is required: the readback is addressed to an instance, and this service has no other transport")
	}
	if err := domain.ValidateInstanceID(req.InstanceID); err != nil {
		return err
	}
	return validateRevision(req.FlakeRevision)
}

func (r *Reader) call(req ports.ReadbackRequest, step string) remote {
	return remote{
		runner:     r.cfg.Runner,
		instanceID: req.InstanceID,
		comment:    req.InstanceID + ":" + step,
		timeout:    r.cfg.CommandTimeout,
	}
}

func (r *Reader) notReady(req ports.ReadbackRequest, fact, reason string) error {
	return &domain.ProfileNotReadyError{
		HostID: req.HostID,
		Fact:   fact,
		Reason: domain.SanitizeMessage(reason),
	}
}

func (r *Reader) rexInStore(ctx context.Context, req ports.ReadbackRequest) (string, string, error) {
	call := r.call(req, "readback-rex")

	result, err := call.run(ctx, command{"readlink", "-f", r.host.rexLink()})
	if err != nil {
		return "", "", fmt.Errorf("resolve the rex binary on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("resolve the rex binary", result); err != nil {
		return "", "", r.notReady(req, FactRexInStore, fmt.Sprintf(
			"%s does not resolve (%v)", r.host.rexLink(), err))
	}
	resolved := strings.TrimSpace(result.Stdout)
	if !strings.HasPrefix(resolved, nixStorePrefix) {
		return "", "", r.notReady(req, FactRexInStore, fmt.Sprintf(
			"rex resolves to %s, which is not in %s", resolved, nixStorePrefix))
	}

	recorded, err := r.recordedRevisions(ctx, req)
	if err != nil {
		return "", "", err
	}
	if len(recorded) == 0 {
		return "", "", r.notReady(req, FactRexInStore, fmt.Sprintf(
			"the host records no deployment under %s", r.host.deployedRoot))
	}
	candidates := append([]string{req.FlakeRevision}, recorded...)
	scanned := make([]string, 0, maxRecordedRevisions+1)
	for _, revision := range candidates {
		if revision == "" || containsString(scanned, revision) {
			continue
		}
		scanned = append(scanned, revision)
		if len(scanned) > maxRecordedRevisions {
			break
		}
	}

	var owners []string
	for _, revision := range scanned {
		result, err := call.run(ctx, command{"readlink", "-f", r.host.marker(revision)})
		if err != nil {
			return "", "", fmt.Errorf("read the deployment record on %s: %w", req.InstanceID, err)
		}
		if result.ExitCode != 0 {
			continue
		}
		if strings.TrimSpace(result.Stdout) == resolved {
			owners = append(owners, revision)
		}
	}
	switch {
	case len(owners) == 0:
		return "", "", r.notReady(req, FactRexInStore, fmt.Sprintf(
			"rex resolves to %s, which belongs to none of the recorded revisions %s",
			resolved, shortRevisions(scanned)))
	case owners[0] != req.FlakeRevision:
		return "", "", r.notReady(req, FactRexInStore, fmt.Sprintf(
			"the host runs the rex binary of revision %s, not the requested %s",
			shortRevision(owners[0]), shortRevision(req.FlakeRevision)))
	}
	return owners[0], resolved, nil
}

func shortRevisions(revisions []string) string {
	abbreviated := make([]string, 0, len(revisions))
	for _, revision := range revisions {
		abbreviated = append(abbreviated, shortRevision(revision))
	}
	return strings.Join(abbreviated, ",")
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func (r *Reader) recordedRevisions(ctx context.Context, req ports.ReadbackRequest) ([]string, error) {
	result, err := r.call(req, "readback-records").run(ctx, command{"ls", "-1", r.host.deployedRoot})
	if err != nil {
		return nil, fmt.Errorf("list the deployment records on %s: %w", req.InstanceID, err)
	}
	if result.ExitCode != 0 {
		return nil, nil
	}
	var revisions []string
	for _, line := range strings.Split(result.Stdout, "\n") {
		name := strings.TrimSpace(line)
		if name == "" || !revisionPattern.MatchString(name) {
			continue
		}
		revisions = append(revisions, name)
	}
	return revisions, nil
}

func (r *Reader) userUnitActive(ctx context.Context, req ports.ReadbackRequest) error {
	argv := command{"systemctl", "--user", "-M", r.host.machine(), "is-active", rexUserUnit}
	result, err := r.call(req, "readback-unit").run(ctx, argv)
	if err != nil {
		return fmt.Errorf("read the rex unit state on %s: %w", req.InstanceID, err)
	}
	state := strings.TrimSpace(result.Stdout)
	if state != stateActive {
		return r.notReady(req, FactUserUnitActive, fmt.Sprintf(
			"systemctl --user is-active %s reported %q", rexUserUnit, state))
	}
	return nil
}

func (r *Reader) serveMapping(ctx context.Context, req ports.ReadbackRequest) (string, error) {
	result, err := r.call(req, "readback-serve").run(ctx, command{"tailscale", "serve", "status"})
	if err != nil {
		return "", fmt.Errorf("read the serve status on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("read the serve status", result); err != nil {
		return "", r.notReady(req, FactServeMapping, err.Error())
	}
	url, mapping, ok := parseServeStatus(result.Stdout)
	if !ok {
		return "", r.notReady(req, FactServeMapping, fmt.Sprintf(
			"tailscale serve publishes no https://<host> mapping of %s on port %s (status: %s)",
			rexListenAddress, servePort, domain.SanitizeMessage(result.Stdout)))
	}
	if mapping != rexListenAddress {
		return "", r.notReady(req, FactServeMapping, fmt.Sprintf(
			"tailscale serve maps HTTPS to %s, not to %s", mapping, rexListenAddress))
	}
	return url, nil
}

func (r *Reader) configLinks(ctx context.Context, req ports.ReadbackRequest) error {
	links := r.host.configLinks()
	argv := append(command{"ls", "-l"}, links...)
	result, err := r.call(req, "readback-links").run(ctx, argv)
	if err != nil {
		return fmt.Errorf("read the profile links on %s: %w", req.InstanceID, err)
	}
	if result.ExitCode != 0 {
		return r.notReady(req, FactProfileLinks, fmt.Sprintf(
			"a profile link is missing (%s)", domain.SanitizeMessage(result.Stderr)))
	}
	for _, link := range links {
		if !strings.Contains(result.Stdout, link) {
			return r.notReady(req, FactProfileLinks, fmt.Sprintf("%s is missing", link))
		}
	}
	return nil
}

func (r *Reader) linger(ctx context.Context, req ports.ReadbackRequest) error {
	argv := command{"loginctl", "show-user", r.host.account, "--property=Linger"}
	result, err := r.call(req, "readback-linger").run(ctx, argv)
	if err != nil {
		return fmt.Errorf("read linger on %s: %w", req.InstanceID, err)
	}
	if err := succeeded("read linger", result); err != nil {
		return r.notReady(req, FactLinger, err.Error())
	}
	if strings.TrimSpace(result.Stdout) != lingerOn {
		return r.notReady(req, FactLinger, fmt.Sprintf(
			"loginctl reports %q; without linger the user service stops when the last session closes and never starts at boot",
			domain.SanitizeMessage(result.Stdout)))
	}
	return nil
}

const lingerOn = "Linger=yes"

func parseServeStatus(status string) (url, mapping string, ok bool) {
	lines := strings.Split(status, "\n")
	for _, line := range lines {
		address, found := strings.CutPrefix(strings.TrimSpace(line), "https://")
		if !found {
			continue
		}
		if index := strings.IndexAny(address, " \t"); index >= 0 {
			address = address[:index]
		}
		address = strings.TrimSuffix(address, "/")
		if address == "" || strings.ContainsAny(address, ":/") {
			continue
		}
		url = "https://" + address
		break
	}
	if url == "" {
		return "", "", false
	}
	for _, line := range lines {
		field := strings.TrimSpace(line)
		index := strings.Index(field, "proxy")
		if index < 0 {
			continue
		}
		target := strings.TrimSpace(field[index+len("proxy"):])
		if cut := strings.Index(target, "://"); cut >= 0 {
			target = target[cut+3:]
		}
		if index := strings.IndexAny(target, " \t"); index >= 0 {
			target = target[:index]
		}
		target = strings.TrimSuffix(target, "/")
		if target == "" {
			continue
		}
		return url, target, true
	}
	return "", "", false
}
