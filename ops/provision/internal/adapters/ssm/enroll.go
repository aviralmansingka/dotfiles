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
	nonceBytes = 16

	stepTimeout    = 5 * time.Minute
	cleanupTimeout = 30 * time.Second

	DefaultDeliveryRetryWindow = 10 * time.Minute

	DefaultDeliveryRetryInterval = 15 * time.Second

	DefaultDeliveryRetryMaxInterval = 2 * time.Minute
)

type EnrollConfig struct {
	Runner              ports.SSMRunner
	Parameters          ports.SSMParameterStore
	Bootstrap           ports.BootstrapGate
	Minter              ports.AuthKeyMinter
	ParameterPrefix     string
	Region              string
	HostKeyPath         string
	Nonce               func() (string, error)
	DeliveryRetryWindow time.Duration
	Now                 func() time.Time
	Sleep               func(ctx context.Context, d time.Duration) error
	Logger              ports.Logger
}

type Enroller struct {
	cfg EnrollConfig
}

var _ ports.HostEnroller = (*Enroller)(nil)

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

func (e *Enroller) Enroll(ctx context.Context, req ports.EnrollRequest) (ports.EnrollResult, error) {
	if err := e.validate(req); err != nil {
		return ports.EnrollResult{}, err
	}
	policy := req.KeyPolicyOrDefault()
	if err := policy.Validate(); err != nil {
		return ports.EnrollResult{}, domain.Invalid("auth_key_policy", err.Error())
	}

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

func (e *Enroller) deliver(ctx context.Context, req ports.EnrollRequest, policy domain.AuthKeyPolicy) (ports.EnrollResult, error) {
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

	if err := e.cfg.Parameters.PutSecureParameter(ctx, ports.SecureParameterRequest{
		Name:  parameter,
		Value: key.Key,
	}); err != nil {
		return ports.EnrollResult{}, err
	}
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
		return ports.EnrollResult{}, &permanentDeliveryError{err: err}
	}

	stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	result, err := e.cfg.Runner.RunCommand(stepCtx, ports.SSMRunRequest{
		InstanceID: req.InstanceID,
		Comment:    req.InstanceID,
		Command:    script,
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
		return ports.EnrollResult{}, fmt.Errorf(
			"deliver the enrollment key over ssm: command did not succeed (status %q, exit %d): %s",
			result.Status, result.ExitCode, domain.SanitizeMessage(result.Stderr))
	}

	deviceID, status, err := deviceFromStatus(result.Stdout, req.TailnetTag)
	if err != nil {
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

type permanentDeliveryError struct{ err error }

func (e *permanentDeliveryError) Error() string { return e.err.Error() }
func (e *permanentDeliveryError) Unwrap() error { return e.err }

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

func (e *Enroller) deleteParameter(ctx context.Context, parameter string) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	return e.cfg.Parameters.DeleteParameter(cleanupCtx, parameter)
}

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

func RandomNonce() (string, error) {
	buf := make([]byte, nonceBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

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

type nodeStatus struct {
	Self struct {
		ID       string   `json:"ID"`
		HostName string   `json:"HostName"`
		Tags     []string `json:"Tags"`
	} `json:"Self"`
}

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

func extractJSONObject(text string) string {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return ""
	}
	return text[start : end+1]
}
