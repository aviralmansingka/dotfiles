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
	// DefaultBootstrapSentinelPath is the file cloud-init writes as its final
	// step, and the only signal this service treats as "the host is ready".
	//
	// It is not the SSM agent's ping status. The agent registers about 25 seconds
	// into a boot; the ubuntu archive, the Nix installer, tailscaled, and the AWS
	// CLI need minutes. Live run 2026-11-30 (instance i-009f93451e0250269) pushed
	// an enrollment key at 28-44 s against an Online agent, and the delivery exited
	// 127 on `aws: not found` because the bootstrap had not finished; it completed
	// at ~196 s.
	DefaultBootstrapSentinelPath = "/var/lib/fleet/bootstrap-complete"

	// DefaultBootstrapTimeout is the ceiling on the whole wait, not on one poll. It
	// is fifteen minutes: a cold boot measured ~196 s, so this leaves room for a
	// slow mirror, a snap store stall, or a cold Nix cache while still bounding a
	// host that will never finish.
	DefaultBootstrapTimeout = 15 * time.Minute

	// DefaultBootstrapInitialInterval is the first gap between polls. A boot that
	// takes minutes does not need a second-level probe.
	DefaultBootstrapInitialInterval = 5 * time.Second

	// DefaultBootstrapMaxInterval caps the exponential backoff, so a long wait
	// settles at one poll a minute instead of a poll every ten minutes.
	DefaultBootstrapMaxInterval = 60 * time.Second

	// defaultProbeTimeout bounds one sentinel probe. It is also what makes an
	// unregistered agent harmless: send-command to a host whose agent has not
	// registered produces no invocation, so the probe gives up on that command and
	// polls again rather than blocking the whole wait on it.
	defaultProbeTimeout = 30 * time.Second

	// cloudInitOutputLog is where cloud-init writes the output of the runcmd
	// script, which is the line that explains a failed bootstrap.
	cloudInitOutputLog = "/var/log/cloud-init-output.log"
	// cloudInitLog is the fallback: the structured log, which exists even when
	// runcmd never started.
	cloudInitLog = "/var/log/cloud-init.log"
	// cloudInitTailLimit truncates the quoted log line. A cloud-init line can carry
	// a whole installer transcript, and the job record is not a log sink.
	cloudInitTailLimit = 300
)

// BootstrapConfig configures the sentinel gate.
type BootstrapConfig struct {
	// Runner carries the probe and the diagnostic tail over SSM Run Command.
	Runner ports.SSMRunner
	// Sentinel is the file the host writes when its bootstrap finishes. Defaults to
	// DefaultBootstrapSentinelPath.
	Sentinel string
	// Timeout is the ceiling on the whole wait. Defaults to DefaultBootstrapTimeout.
	Timeout time.Duration
	// InitialInterval is the first poll gap. Defaults to
	// DefaultBootstrapInitialInterval.
	InitialInterval time.Duration
	// MaxInterval caps the backoff. Defaults to DefaultBootstrapMaxInterval.
	MaxInterval time.Duration
	// ProbeTimeout bounds one probe command. Defaults to defaultProbeTimeout.
	ProbeTimeout time.Duration
	// Now and Sleep are the clock. They default to the wall clock and exist so a
	// test can drive a fifteen-minute wait without waiting fifteen minutes.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
	// Logger records each poll outcome. Optional.
	Logger ports.Logger
}

// BootstrapGate waits for the host's own completion sentinel.
//
// Every poll is one SSM Run Command that reads the sentinel path, so the answer
// comes from the host and not from the control plane's opinion of the agent. The
// gate is the first step of enrollment, before anything is minted.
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

// NewBootstrapGate validates the configuration and builds the gate.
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

// Sentinel returns the path this gate waits for.
func (g *BootstrapGate) Sentinel() string { return g.sentinel }

// AwaitBootstrap implements ports.BootstrapGate: it polls the sentinel with
// exponential backoff until it appears or the ceiling is reached.
//
// An unreachable agent, a command that has not materialized yet, and a host that
// answered "not present" are all the same answer here: "not yet". That is
// deliberate — the gate is the one place that expects a host in the middle of a
// five-minute bootstrap, so it does not fail on the first thing that is missing.
// It fails once, at the end, with the sentinel, the elapsed wait, and the last
// cloud-init line, which names the failing step instead of its symptom.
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
		// The last wait is what is left of the budget, never longer, so the final
		// poll lands on the ceiling instead of the wait ending early. The elapsed
		// time in the error is what was actually spent.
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

// probeSentinel runs one read of the sentinel path. It reports whether the file
// exists and the timestamp inside it.
//
// A transport error or a non-zero exit is "not present yet", not a failure: the
// first polls of a real boot hit both. Only a reply that belongs to another host
// is refused, because that is a control-plane defect and not a slow bootstrap.
func (g *BootstrapGate) probeSentinel(ctx context.Context, instanceID string, deadline time.Time) (bool, string, error) {
	result, err := g.run(ctx, instanceID, fmt.Sprintf(
		"if [ -f %[1]s ]; then cat %[1]s; else echo 'sentinel absent' >&2; exit 1; fi", g.sentinel), deadline)
	if err != nil {
		if errors.Is(err, errForeignReply) {
			return false, "", err
		}
		// Not ready yet: an unregistered agent, a command that has not materialized,
		// a host still in its installer. The wait is what handles this.
		return false, "", nil
	}
	if result.ExitCode != 0 || result.Status != statusSuccess {
		return false, "", nil
	}
	return true, firstLine(result.Stdout), nil
}

// cloudInitTail reads the last cloud-init log line the host will give up, for the
// failure message. It is best effort: a host that cannot answer adds no detail,
// and it never turns into a second error.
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

// run sends one probe command with its own timeout, clamped to the wait's
// remaining budget so a slow probe cannot outlive the gate.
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

// errForeignReply marks a reply that names another instance. It is a
// control-plane defect rather than a slow bootstrap, so the gate refuses it
// instead of polling through it.
var errForeignReply = errors.New("ssm: refusing a reply that belongs to another host")

// firstLine returns the first non-empty line of text, trimmed.
func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// validateSentinelPath keeps the path one shell word: it is interpolated into a
// probe command, so it must be absolute and hold nothing a shell would interpret.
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
