package ssm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const (
	// nonceBytes is the entropy of the per-attempt parameter segment. 128 bits
	// makes a collision between two attempts on the same host implausible, and the
	// nonce is what ties one command to one parameter.
	nonceBytes = 16

	// stepTimeout bounds the one command that delivers a key.
	stepTimeout = 5 * time.Minute
	// cleanupTimeout bounds the parameter deletion, which runs on the success and
	// on the failure path with a context that outlives the failure.
	cleanupTimeout = 30 * time.Second

	// DefaultDeliveryRetryWindow is how long a failed delivery is retried. It is
	// defence in depth behind the bootstrap gate: the gate waits for cloud-init to
	// finish, so a host that reaches the delivery command has its tools, but a
	// control-plane hiccup or one last package lock can still fail a single
	// attempt. Ten minutes is longer than the whole measured bootstrap (~196 s) and
	// shorter than the gate's ceiling, so a create that cannot deliver still ends.
	DefaultDeliveryRetryWindow = 10 * time.Minute

	// DefaultDeliveryRetryInterval is the first gap between delivery attempts.
	DefaultDeliveryRetryInterval = 15 * time.Second

	// DefaultDeliveryRetryMaxInterval caps that backoff.
	DefaultDeliveryRetryMaxInterval = 2 * time.Minute
)

// EnrollConfig is the enroller's collaborators and non-secret settings. Region,
// ParameterPrefix, and HostKeyPath must agree with the client configuration and
// with terraform/aws/main.tf; TestInstanceRoleReadsOnlyItsOwnEnrollmentPrefix
// binds the prefix, and the region is the one the provider pins.
type EnrollConfig struct {
	// Runner delivers the enrollment command over SSM Run Command.
	Runner ports.SSMRunner
	// Parameters stores and deletes the encrypted parameter that carries the key.
	Parameters ports.SSMParameterStore
	// Bootstrap is the gate: the host's own completion sentinel, read over SSM Run
	// Command. It replaces the SSM agent's ping status as the readiness signal,
	// because the agent is Online about 25 seconds into a boot and the tools this
	// enrollment needs arrive minutes later.
	Bootstrap ports.BootstrapGate // Minter mints the single-use, preauthorized enrollment key.
	Minter    ports.AuthKeyMinter
	// ParameterPrefix is the store path host parameters live under. Defaults to
	// DefaultParameterPrefix.
	ParameterPrefix string
	// Region is the region of the parameter and of the host's own read. Defaults
	// to DefaultRegion.
	Region string
	// HostKeyPath is where the host writes the key. Defaults to
	// DefaultHostKeyPath, and must live under /run so a reboot removes it.
	HostKeyPath string
	// Nonce mints the parameter's last path segment. Defaults to 128 random bits,
	// which is what production uses; a test substitutes a fixed value so the
	// parameter name is assertable.
	Nonce func() (string, error)
	// DeliveryRetryWindow is how long a failed delivery attempt is retried, with a
	// fresh single-use key per attempt. Defaults to DefaultDeliveryRetryWindow.
	DeliveryRetryWindow time.Duration
	// Now and Sleep drive the retry backoff. They default to the wall clock and
	// exist so a test can prove the window without waiting for it.
	Now    func() time.Time
	Sleep  func(ctx context.Context, d time.Duration) error
	Logger ports.Logger
}

// Enroller enrolls a host through the SSM control plane only.
type Enroller struct {
	cfg EnrollConfig
}

var _ ports.HostEnroller = (*Enroller)(nil)

// NewEnroller validates the configuration and builds the enroller.
func NewEnroller(cfg EnrollConfig) (*Enroller, error) {
	switch {
	case cfg.Runner == nil:
		return nil, errors.New("ssm: run-command transport is required")
	case cfg.Parameters == nil:
		return nil, errors.New("ssm: parameter store is required")
	case cfg.Bootstrap == nil:
		return nil, errors.New("ssm: bootstrap gate is required")
	case cfg.Minter == nil:
		return nil, errors.New("ssm: auth-key minter is required")
	case cfg.Logger == nil:
		return nil, errors.New("ssm: logger is required")
	}
	if cfg.ParameterPrefix == "" {
		cfg.ParameterPrefix = DefaultParameterPrefix
	}
	if err := ValidateParameterName(cfg.ParameterPrefix); err != nil {
		return nil, fmt.Errorf("ssm: parameter prefix: %w", err)
	}
	if cfg.Region == "" {
		cfg.Region = DefaultRegion
	}
	if err := domain.ValidateAWSRegion(cfg.Region); err != nil {
		return nil, fmt.Errorf("ssm: region: %w", err)
	}
	if cfg.HostKeyPath == "" {
		cfg.HostKeyPath = DefaultHostKeyPath
	}
	if !strings.HasPrefix(cfg.HostKeyPath, "/run/") {
		return nil, fmt.Errorf("ssm: host key path %q must live under /run", cfg.HostKeyPath)
	}
	if strings.ContainsAny(cfg.HostKeyPath, "'\"`$ \t") {
		return nil, fmt.Errorf("ssm: host key path %q must not contain quotes, whitespace, or shell metacharacters", cfg.HostKeyPath)
	}
	if cfg.Nonce == nil {
		cfg.Nonce = RandomNonce
	}
	if cfg.DeliveryRetryWindow <= 0 {
		cfg.DeliveryRetryWindow = DefaultDeliveryRetryWindow
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Sleep == nil {
		cfg.Sleep = waitFor
	}
	return &Enroller{cfg: cfg}, nil
}

// Enroll implements ports.HostEnroller.
//
// The order is the security property, and the tests assert it:
//  1. wait for the host's bootstrap sentinel. The SSM agent is Online about 25
//     seconds into a boot and the tools this enrollment needs are minutes behind
//     it, so an Online agent is not readiness: it is a host whose `aws` is not
//     installed yet. Nothing is minted, and no command is sent, until the host
//     writes its own completion sentinel;
//  2. only then mint the enrollment key;
//  3. store it as a SecureString at <prefix>/<host>/<nonce> under the AWS-managed
//     `alias/aws/ssm` key, so the command that delivers it carries a path, never a
//     value;
//  4. run the host script through SSM Run Command addressed by instance id: read
//     the parameter, write /run/fleet-enroll.key 0600, `tailscale up
//     --auth-key=file:`, remove the file;
//  5. delete the parameter on success and on failure.
//
// Steps 2-5 are one attempt, and an attempt that fails for a reason another attempt
// could fix is retried inside DeliveryRetryWindow with a *fresh* single-use key:
// reusing the previous key would fail on a host that had already consumed it
// mid-join, and reporting that as a delivery failure would call a joined host
// broken. This window is defence in depth behind the gate, which is what makes the
// delivery run against a host that has its tools at all.
func (e *Enroller) Enroll(ctx context.Context, req ports.EnrollRequest) (ports.EnrollResult, error) {
	if err := e.validate(req); err != nil {
		return ports.EnrollResult{}, err
	}
	policy := req.KeyPolicyOrDefault()
	if err := policy.Validate(); err != nil {
		return ports.EnrollResult{}, domain.Invalid("auth_key_policy", err.Error())
	}

	// 1. Fail closed until the host says its bootstrap finished, before any key is
	// minted.
	boot, err := e.cfg.Bootstrap.AwaitBootstrap(ctx, req.InstanceID)
	if err != nil {
		return ports.EnrollResult{}, fmt.Errorf("enrollment transport for %s is not ready: %w", req.InstanceID, err)
	}
	e.cfg.Logger.Info("host.enroll.bootstrap_complete",
		"instance_id", boot.InstanceID,
		"sentinel", boot.Sentinel,
		"completed_at", boot.CompletedAt,
		"waited", boot.Waited.Round(time.Second).String(),
	)

	deadline := e.cfg.Now().Add(e.cfg.DeliveryRetryWindow)
	interval := DefaultDeliveryRetryInterval
	var lastErr error
	for attempt := 1; ; attempt++ {
		result, err := e.deliver(ctx, req, policy)
		if err == nil {
			return result, nil
		}
		if !deliveryRetryable(err) {
			return ports.EnrollResult{}, err
		}
		lastErr = err
		if ctx.Err() != nil {
			return ports.EnrollResult{}, err
		}
		// Stop when the next wait would end after the window. Each attempt mints its
		// own key, so nothing is left behind by stopping here.
		if !e.cfg.Now().Add(interval).Before(deadline) {
			break
		}
		e.cfg.Logger.Warn("host.enroll.delivery_retry",
			"host_id", req.HostID,
			"instance_id", req.InstanceID,
			"attempt", attempt,
			"in", interval.String(),
			"error", domain.SanitizeMessage(err.Error()),
		)
		if sleepErr := e.cfg.Sleep(ctx, interval); sleepErr != nil {
			return ports.EnrollResult{}, fmt.Errorf("ssm: wait to retry the enrollment delivery: %w", sleepErr)
		}
		if interval < DefaultDeliveryRetryMaxInterval {
			interval *= 2
			if interval > DefaultDeliveryRetryMaxInterval {
				interval = DefaultDeliveryRetryMaxInterval
			}
		}
	}
	e.cfg.Logger.Error("host.enroll.delivery_gave_up",
		"host_id", req.HostID,
		"instance_id", req.InstanceID,
		"window", e.cfg.DeliveryRetryWindow.String(),
		"error", domain.SanitizeMessage(lastErr.Error()),
	)
	return ports.EnrollResult{}, lastErr
}

// deliver is one delivery attempt: mint a fresh key, store it, run the host
// script, and delete the parameter on both paths.
func (e *Enroller) deliver(ctx context.Context, req ports.EnrollRequest, policy domain.AuthKeyPolicy) (ports.EnrollResult, error) {
	// 2. Mint, now that the host has proven its bootstrap finished.
	key, err := e.cfg.Minter.MintAuthKey(ctx, ports.AuthKeyRequest{
		HostID:   req.HostID,
		HostName: req.Name,
		Tag:      req.TailnetTag,
		Policy:   policy,
	})
	if err != nil {
		return ports.EnrollResult{}, err
	}
	defer key.Key.Destroy()

	nonce, err := e.cfg.Nonce()
	if err != nil {
		return ports.EnrollResult{}, fmt.Errorf("ssm: mint the enrollment nonce: %w", err)
	}
	if err := validateNonce(nonce); err != nil {
		return ports.EnrollResult{}, err
	}
	parameter := path.Join(e.cfg.ParameterPrefix, req.Name, nonce)

	// 3. Store the key. Until this succeeds there is nothing to clean up.
	if err := e.cfg.Parameters.PutSecureParameter(ctx, ports.SecureParameterRequest{
		Name:  parameter,
		Value: key.Key,
	}); err != nil {
		return ports.EnrollResult{}, err
	}
	// 4. The parameter does not outlive the attempt: it is deleted on the success
	// and on the failure path, with a context the failure cannot cancel.
	result, err := e.run(ctx, req, parameter, nonce)
	if deleteErr := e.deleteParameter(ctx, parameter); deleteErr != nil {
		if err == nil {
			return ports.EnrollResult{}, deleteErr
		}
		e.cfg.Logger.Error("host.enroll.parameter_cleanup_failed",
			"parameter", parameter,
			"error", domain.SanitizeMessage(deleteErr.Error()),
		)
	}
	return result, err
}

// run delivers the command and reads back the node identity it reports.
func (e *Enroller) run(ctx context.Context, req ports.EnrollRequest, parameter, nonce string) (ports.EnrollResult, error) {
	script, err := Script(ScriptOptions{
		ParameterName: parameter,
		Nonce:         nonce,
		Region:        e.cfg.Region,
		HostKeyPath:   e.cfg.HostKeyPath,
		HostName:      req.Name,
		Tag:           req.TailnetTag,
	})
	if err != nil {
		// The script is built from the request's own fields, so a build failure is
		// the same failure on every attempt.
		return ports.EnrollResult{}, &permanentDeliveryError{err: err}
	}

	stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	result, err := e.cfg.Runner.RunCommand(stepCtx, ports.SSMRunRequest{
		InstanceID: req.InstanceID,
		// The comment is the correlation token: a reply from another invocation
		// carries another value and is refused below.
		Comment: req.InstanceID,
		Command: script,
	})
	if err != nil {
		return ports.EnrollResult{}, fmt.Errorf("deliver the enrollment key over ssm: %w", err)
	}
	if result.InstanceID != req.InstanceID {
		return ports.EnrollResult{}, fmt.Errorf(
			"deliver the enrollment key over ssm: reply names instance %q, not %q", result.InstanceID, req.InstanceID)
	}
	if result.Comment != req.InstanceID {
		return ports.EnrollResult{}, fmt.Errorf(
			"deliver the enrollment key over ssm: reply correlation comment %q does not match %q", result.Comment, req.InstanceID)
	}
	if result.Status != statusSuccess || result.ExitCode != 0 {
		// Only stderr is quoted, and it is sanitized: stdout of a successful run is
		// the node status, and a credential must never reach a job record.
		return ports.EnrollResult{}, fmt.Errorf(
			"deliver the enrollment key over ssm: command did not succeed (status %q, exit %d): %s",
			result.Status, result.ExitCode, domain.SanitizeMessage(result.Stderr))
	}

	deviceID, status, err := deviceFromStatus(result.Stdout, req.TailnetTag)
	if err != nil {
		// The host joined, or failed to, for a reason another attempt cannot change:
		// the tag comes from the approved profile, and a second key would be spent on
		// the same refusal.
		return ports.EnrollResult{}, &permanentDeliveryError{err: err}
	}
	e.cfg.Logger.Info("host.enroll.joined",
		"host_id", req.HostID,
		"device_id", deviceID,
		"tailnet_tag", req.TailnetTag,
		"node_hostname", status.Self.HostName,
	)
	return ports.EnrollResult{
		DeviceID:   deviceID,
		TailnetTag: req.TailnetTag,
	}, nil
}

// permanentDeliveryError marks a delivery failure a retry cannot change. It is
// unwrapped into the message the caller sees; it only decides whether the window
// spends another single-use key.
type permanentDeliveryError struct{ err error }

func (e *permanentDeliveryError) Error() string { return e.err.Error() }
func (e *permanentDeliveryError) Unwrap() error { return e.err }

// deliveryRetryable reports whether another attempt, with a fresh key, can change
// the outcome. Transport failures, a command that exited non-zero, and a mint or
// parameter-store call that failed are all worth another attempt inside the
// window; a request that cannot be built and a host that joined with the wrong
// identity are not.
func deliveryRetryable(err error) bool {
	var permanent *permanentDeliveryError
	if errors.As(err, &permanent) {
		return false
	}
	var invalid *domain.ValidationError
	if errors.As(err, &invalid) {
		return false
	}
	var notImplemented *domain.NotImplementedError
	if errors.As(err, &notImplemented) {
		return false
	}
	return true
}

// deleteParameter removes the parameter with a context that is not cancelled by
// the failure that triggered the cleanup.
func (e *Enroller) deleteParameter(ctx context.Context, parameter string) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	return e.cfg.Parameters.DeleteParameter(cleanupCtx, parameter)
}

// validate refuses a request before any I/O. The tag must be the approved one,
// the instance id must be well formed, and the host name must be a name, because
// all three are interpolated into the host script.
func (e *Enroller) validate(req ports.EnrollRequest) error {
	if strings.TrimSpace(req.HostID) == "" {
		return domain.Invalid("host_id", "is required")
	}
	if err := domain.ValidateHostName(req.Name); err != nil {
		return err
	}
	if err := domain.ValidateInstanceID(req.InstanceID); err != nil {
		return err
	}
	if err := domain.ValidateTailnetTag(req.TailnetTag); err != nil {
		return err
	}
	if !domain.IsApprovedTailnetTag(req.TailnetTag) {
		return domain.Invalid("tailnet_tag",
			fmt.Sprintf("%q is not the approved tag %q", req.TailnetTag, domain.ApprovedTailnetTag))
	}
	return nil
}

// RandomNonce returns 128 random bits as lowercase hex.
func RandomNonce() (string, error) {
	buf := make([]byte, nonceBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// validateNonce enforces the shape of the parameter's last path segment. It must
// be a name segment, because it is interpolated into the store path and compared
// by the host script.
func validateNonce(nonce string) error {
	if nonce == "" {
		return errors.New("ssm: the enrollment nonce is empty")
	}
	for _, r := range nonce {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
		default:
			return fmt.Errorf("ssm: the enrollment nonce %q must be lowercase alphanumeric with dashes", nonce)
		}
	}
	return nil
}

// nodeStatus is the part of `tailscale status --json` this adapter reads.
type nodeStatus struct {
	Self struct {
		ID       string   `json:"ID"`
		HostName string   `json:"HostName"`
		Tags     []string `json:"Tags"`
	} `json:"Self"`
}

// deviceFromStatus parses the host's reported node status and confirms the tag it
// registered with.
func deviceFromStatus(stdout, wantTag string) (string, nodeStatus, error) {
	var status nodeStatus
	body := extractJSONObject(stdout)
	if body == "" {
		return "", status, errors.New("deliver the enrollment key over ssm: the host reported no node status")
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil {
		return "", status, fmt.Errorf("deliver the enrollment key over ssm: node status is not JSON: %w", err)
	}
	if strings.TrimSpace(status.Self.ID) == "" {
		return "", status, errors.New("deliver the enrollment key over ssm: node status reported no device id")
	}
	for _, tag := range status.Self.Tags {
		if tag == wantTag {
			return status.Self.ID, status, nil
		}
	}
	return "", status, fmt.Errorf(
		"deliver the enrollment key over ssm: node joined with tags %v, which do not include the approved tag %q",
		status.Self.Tags, wantTag)
}

// extractJSONObject returns the first top-level JSON object in text. The host
// script prints nothing but `tailscale status --json`, and a tolerant slice keeps
// one chatty line from failing an enrollment that succeeded.
func extractJSONObject(text string) string {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return ""
	}
	return text[start : end+1]
}
