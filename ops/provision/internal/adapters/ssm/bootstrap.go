package ssm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const (
	DefaultBootstrapSentinelPath = "/var/lib/fleet/bootstrap-complete"

	DefaultBootstrapTimeout = 15 * time.Minute

	DefaultBootstrapInitialInterval = 5 * time.Second

	DefaultBootstrapMaxInterval = 60 * time.Second

	defaultProbeTimeout = 30 * time.Second

	cloudInitOutputLog = "/var/log/cloud-init-output.log"
	cloudInitLog       = "/var/log/cloud-init.log"
	cloudInitTailLimit = 300
)

type BootstrapConfig struct {
	Runner          ports.SSMRunner
	Sentinel        string
	Timeout         time.Duration
	InitialInterval time.Duration
	MaxInterval     time.Duration
	ProbeTimeout    time.Duration
	Now             func() time.Time
	Sleep           func(ctx context.Context, d time.Duration) error
	Logger          ports.Logger
}

type BootstrapGate struct {
	runner   ports.SSMRunner
	sentinel string
	timeout  time.Duration
	initial  time.Duration
	max      time.Duration
	probe    time.Duration
	now      func() time.Time
	sleep    func(ctx context.Context, d time.Duration) error
	logger   ports.Logger
}

var _ ports.BootstrapGate = (*BootstrapGate)(nil)

func NewBootstrapGate(cfg BootstrapConfig) (*BootstrapGate, error) {
	if cfg.Runner == nil {
		return nil, errors.New("ssm: the bootstrap gate needs a run-command transport")
	}
	sentinel := cfg.Sentinel
	if sentinel == "" {
		sentinel = DefaultBootstrapSentinelPath
	}
	if err := validateSentinelPath(sentinel); err != nil {
		return nil, err
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultBootstrapTimeout
	}
	initial := cfg.InitialInterval
	if initial <= 0 {
		initial = DefaultBootstrapInitialInterval
	}
	maxInterval := cfg.MaxInterval
	if maxInterval <= 0 {
		maxInterval = DefaultBootstrapMaxInterval
	}
	if initial > maxInterval {
		return nil, errors.New("ssm: the bootstrap poll interval must not exceed its maximum")
	}
	if initial > timeout {
		return nil, errors.New("ssm: the bootstrap poll interval must not exceed the bootstrap timeout")
	}
	probe := cfg.ProbeTimeout
	if probe <= 0 {
		probe = defaultProbeTimeout
	}
	if probe > timeout {
		return nil, errors.New("ssm: the bootstrap probe timeout must not exceed the bootstrap timeout")
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	sleep := cfg.Sleep
	if sleep == nil {
		sleep = waitFor
	}
	return &BootstrapGate{
		runner:   cfg.Runner,
		sentinel: sentinel,
		timeout:  timeout,
		initial:  initial,
		max:      maxInterval,
		probe:    probe,
		now:      now,
		sleep:    sleep,
		logger:   cfg.Logger,
	}, nil
}

func (g *BootstrapGate) Sentinel() string { return g.sentinel }

func (g *BootstrapGate) AwaitBootstrap(ctx context.Context, instanceID string) (ports.BootstrapStatus, error) {
	if err := domain.ValidateInstanceID(instanceID); err != nil {
		return ports.BootstrapStatus{}, err
	}
	start := g.now()
	deadline := start.Add(g.timeout)
	interval := g.initial
	status := ports.BootstrapStatus{InstanceID: instanceID, Sentinel: g.sentinel}

	for poll := 1; ; poll++ {
		present, completedAt, err := g.probeSentinel(ctx, instanceID, deadline)
		if err != nil {
			return status, err
		}
		if present {
			status.CompletedAt = completedAt
			status.Waited = g.now().Sub(start)
			if g.logger != nil {
				g.logger.Info("host.bootstrap.complete",
					"instance_id", instanceID,
					"sentinel", g.sentinel,
					"completed_at", completedAt,
					"polls", poll,
					"waited", status.Waited.Round(time.Second).String(),
				)
			}
			return status, nil
		}
		if err := ctx.Err(); err != nil {
			return status, fmt.Errorf("ssm: wait for the bootstrap sentinel on %s: %w", instanceID, err)
		}
		remaining := deadline.Sub(g.now())
		if remaining <= 0 {
			break
		}
		if interval > remaining {
			interval = remaining
		}
		if err := g.sleep(ctx, interval); err != nil {
			return status, fmt.Errorf("ssm: wait for the bootstrap sentinel on %s: %w", instanceID, err)
		}
		if interval < g.max {
			interval *= 2
			if interval > g.max {
				interval = g.max
			}
		}
	}

	waited := g.now().Sub(start)
	status.Waited = waited
	return status, fmt.Errorf("wait for the bootstrap sentinel on %s: %w", instanceID, &domain.BootstrapIncompleteError{
		InstanceID:    instanceID,
		Sentinel:      g.sentinel,
		Waited:        waited,
		CloudInitTail: g.cloudInitTail(ctx, instanceID),
	})
}

func (g *BootstrapGate) probeSentinel(ctx context.Context, instanceID string, deadline time.Time) (bool, string, error) {
	result, err := g.run(ctx, instanceID, fmt.Sprintf(
		"if [ -f %[1]s ]; then cat %[1]s; else echo 'sentinel absent' >&2; exit 1; fi", g.sentinel), deadline)
	if err != nil {
		if errors.Is(err, errForeignReply) {
			return false, "", err
		}
		return false, "", nil
	}
	if result.ExitCode != 0 || result.Status != statusSuccess {
		return false, "", nil
	}
	return true, firstLine(result.Stdout), nil
}

func (g *BootstrapGate) cloudInitTail(ctx context.Context, instanceID string) string {
	result, err := g.run(ctx, instanceID, fmt.Sprintf(
		"for f in %s %s; do if [ -f \"$f\" ]; then tail -n 1 \"$f\"; fi; done",
		cloudInitOutputLog, cloudInitLog), g.now().Add(g.probe))
	if err != nil || result.ExitCode != 0 {
		return ""
	}
	tail := strings.TrimSpace(result.Stdout)
	if tail == "" {
		return ""
	}
	if len(tail) > cloudInitTailLimit {
		tail = tail[:cloudInitTailLimit] + "..."
	}
	return tail
}

func (g *BootstrapGate) run(ctx context.Context, instanceID, command string, deadline time.Time) (ports.SSMRunResult, error) {
	timeout := g.probe
	if remaining := deadline.Sub(g.now()); remaining < timeout {
		timeout = remaining
	}
	if timeout <= 0 {
		return ports.SSMRunResult{}, context.DeadlineExceeded
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := g.runner.RunCommand(probeCtx, ports.SSMRunRequest{
		InstanceID: instanceID,
		Comment:    instanceID,
		Command:    command,
	})
	if err != nil {
		return ports.SSMRunResult{}, err
	}
	if result.InstanceID != instanceID {
		return ports.SSMRunResult{}, fmt.Errorf(
			"%w: the bootstrap probe for %s answered for %q", errForeignReply, instanceID, result.InstanceID)
	}
	return result, nil
}

var errForeignReply = errors.New("ssm: refusing a reply that belongs to another host")

func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func validateSentinelPath(path string) error {
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("ssm: the bootstrap sentinel %q must be an absolute path", path)
	}
	for _, r := range path {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '/', r == '.', r == '-', r == '_':
		default:
			return fmt.Errorf("ssm: the bootstrap sentinel %q must hold only letters, digits, and / . - _", path)
		}
	}
	return nil
}
