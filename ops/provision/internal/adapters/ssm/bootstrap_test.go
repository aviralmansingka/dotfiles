package ssm_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/ssm"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 30, 12, 36, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

func (c *fakeClock) elapsed() time.Duration {
	var total time.Duration
	for _, d := range c.sleeps {
		total += d
	}
	return total
}

type sentinelRunner struct {
	online       string
	appearsAfter int
	offlinePolls int
	logTail      string

	polls      int
	probes     []string
	logQueries int
}

func (r *sentinelRunner) RunCommand(_ context.Context, req ports.SSMRunRequest) (ports.SSMRunResult, error) {
	if strings.Contains(req.Command, "cloud-init") {
		r.logQueries++
		return ports.SSMRunResult{
			InstanceID: req.InstanceID,
			Comment:    req.Comment,
			Status:     "Success",
			Stdout:     r.logTail + "\n",
		}, nil
	}
	r.polls++
	r.probes = append(r.probes, req.Command)
	if r.polls <= r.offlinePolls {
		return ports.SSMRunResult{}, errors.New("ssm: poll invocation abc: InvocationDoesNotExist")
	}
	if r.appearsAfter == 0 || r.polls < r.appearsAfter {
		return ports.SSMRunResult{
			InstanceID: req.InstanceID,
			Comment:    req.Comment,
			Status:     "Failed",
			ExitCode:   1,
			Stderr:     "sentinel absent",
		}, nil
	}
	return ports.SSMRunResult{
		InstanceID: req.InstanceID,
		Comment:    req.Comment,
		Status:     "Success",
		Stdout:     "2026-11-30T12:39:15Z\n",
	}, nil
}

func newGate(t *testing.T, runner *sentinelRunner, clock *fakeClock, timeout time.Duration, sentinel string) *ssm.BootstrapGate {
	t.Helper()
	gate, err := ssm.NewBootstrapGate(ssm.BootstrapConfig{
		Runner:          runner,
		Sentinel:        sentinel,
		Timeout:         timeout,
		InitialInterval: 5 * time.Second,
		MaxInterval:     60 * time.Second,
		Now:             clock.Now,
		Sleep:           clock.Sleep,
	})
	if err != nil {
		t.Fatalf("NewBootstrapGate: %v", err)
	}
	return gate
}

func TestGateTreatsAnOnlineAgentWithoutTheSentinelAsNotReady(t *testing.T) {
	t.Parallel()
	runner := &sentinelRunner{online: "Online", appearsAfter: 0, logTail: "Cloud-init v. 24.1 running 'modules:final'"}
	if runner.online != "Online" {
		t.Fatal("the fake must report the agent Online: that is the answer the old gate acted on")
	}
	clock := newFakeClock()
	gate := newGate(t, runner, clock, time.Minute, filepath.Join(t.TempDir(), "bootstrap-complete"))

	_, err := gate.AwaitBootstrap(context.Background(), instanceID)
	if err == nil {
		t.Fatal("the gate released on an Online agent with no sentinel: that is the 2026-11-30 race")
	}
	var incomplete *domain.BootstrapIncompleteError
	if !errors.As(err, &incomplete) {
		t.Fatalf("error does not wrap BootstrapIncompleteError: %v", err)
	}
	if runner.polls < 2 {
		t.Fatalf("probes = %d, want the gate to keep asking rather than believing the ping status", runner.polls)
	}

	f := newFixture(t)
	f.bootstrap.err = err
	if _, enrollErr := f.enroller(t).Enroll(context.Background(), f.request); enrollErr == nil {
		t.Fatal("Enroll must refuse when the sentinel never appeared")
	}
	if f.minter.MintCount() != 0 {
		t.Fatalf("mints = %d, want 0: an Online agent is not readiness", f.minter.MintCount())
	}
	if len(f.params.puts) != 0 {
		t.Fatalf("parameter writes = %d, want 0", len(f.params.puts))
	}
	if len(f.host.requests) != 0 {
		t.Fatalf("run commands = %d, want 0: no delivery command may reach a host that is still installing", len(f.host.requests))
	}
}

func TestGateDeliversOnceWhenTheSentinelAppearsOnTheThirdPoll(t *testing.T) {
	t.Parallel()
	runner := &sentinelRunner{appearsAfter: 3}
	clock := newFakeClock()
	gate := newGate(t, runner, clock, ssm.DefaultBootstrapTimeout, filepath.Join(t.TempDir(), "bootstrap-complete"))

	f := newFixture(t)
	f.gate = gate

	result, err := f.enroller(t).Enroll(context.Background(), f.request)
	if err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if result.DeviceID != "nABCDEF123" {
		t.Fatalf("device id = %q, want the id the host reported", result.DeviceID)
	}

	if runner.polls != 3 {
		t.Fatalf("sentinel probes = %d, want 3", runner.polls)
	}
	want := []time.Duration{5 * time.Second, 10 * time.Second}
	if len(clock.sleeps) != len(want) {
		t.Fatalf("backoffs = %v, want %v", clock.sleeps, want)
	}
	for i, d := range want {
		if clock.sleeps[i] != d {
			t.Fatalf("backoff %d = %s, want %s (exponential from 5s)", i+1, clock.sleeps[i], d)
		}
	}

	if f.minter.MintCount() != 1 {
		t.Fatalf("mints = %d, want 1", f.minter.MintCount())
	}
	if len(f.params.puts) != 1 {
		t.Fatalf("parameter writes = %d, want 1", len(f.params.puts))
	}
	if len(f.host.requests) != 1 {
		t.Fatalf("delivery commands = %d, want 1", len(f.host.requests))
	}
	for _, probe := range runner.probes {
		if strings.Contains(probe, "/fleet/enroll") || strings.Contains(probe, fakeAuthKey) {
			t.Fatalf("a sentinel probe carries enrollment material: %q", probe)
		}
	}
}

func TestGateFailsInsideItsCeilingWithTheSentinelAndTheCloudInitTail(t *testing.T) {
	t.Parallel()
	const tail = "/var/lib/cloud/instance/scripts/runcmd: nix: command not found"
	runner := &sentinelRunner{appearsAfter: 0, logTail: tail}
	clock := newFakeClock()
	sentinel := filepath.Join(t.TempDir(), "bootstrap-complete")
	gate := newGate(t, runner, clock, ssm.DefaultBootstrapTimeout, sentinel)

	start := clock.Now()
	_, err := gate.AwaitBootstrap(context.Background(), instanceID)
	if err == nil {
		t.Fatal("the gate must fail when the sentinel never appears")
	}

	elapsed := clock.Now().Sub(start)
	if ssm.DefaultBootstrapTimeout != 15*time.Minute {
		t.Fatalf("DefaultBootstrapTimeout = %s, want 15m", ssm.DefaultBootstrapTimeout)
	}
	if elapsed > ssm.DefaultBootstrapTimeout {
		t.Fatalf("the gate failed after %s of simulated time, past its %s ceiling", elapsed, ssm.DefaultBootstrapTimeout)
	}
	if elapsed < 10*time.Minute {
		t.Fatalf("the gate gave up after %s: a bootstrap measured at ~196 s deserves a real wait", elapsed)
	}
	if runner.polls < 5 {
		t.Fatalf("probes = %d, want the gate to keep polling across the window", runner.polls)
	}
	for i, d := range clock.sleeps {
		if d > 60*time.Second {
			t.Fatalf("backoff %d = %s, over the 60s cap", i+1, d)
		}
	}
	if len(clock.sleeps) > 2 && clock.sleeps[2] <= clock.sleeps[1] {
		t.Fatalf("backoff is not exponential: %v", clock.sleeps)
	}

	var incomplete *domain.BootstrapIncompleteError
	if !errors.As(err, &incomplete) {
		t.Fatalf("error does not wrap BootstrapIncompleteError: %v", err)
	}
	message := err.Error()
	elapsedText := incomplete.Waited.Round(time.Second).String()
	for _, want := range []string{sentinel, elapsedText, tail} {
		if !strings.Contains(message, want) {
			t.Fatalf("timeout message does not contain %q: %s", want, message)
		}
	}
	if !strings.Contains(message, "cloud-init") {
		t.Fatalf("timeout message does not name cloud-init: %s", message)
	}
	if incomplete.Waited <= 0 || incomplete.Waited > ssm.DefaultBootstrapTimeout {
		t.Fatalf("Waited = %s, want the elapsed wait inside the ceiling", incomplete.Waited)
	}
	if runner.logQueries != 1 {
		t.Fatalf("cloud-init tail queries = %d, want exactly 1", runner.logQueries)
	}
}

func TestGateKeepsWaitingWhileTheAgentHasNotRegistered(t *testing.T) {
	t.Parallel()
	runner := &sentinelRunner{offlinePolls: 2, appearsAfter: 4}
	clock := newFakeClock()
	gate := newGate(t, runner, clock, ssm.DefaultBootstrapTimeout, filepath.Join(t.TempDir(), "bootstrap-complete"))

	status, err := gate.AwaitBootstrap(context.Background(), instanceID)
	if err != nil {
		t.Fatalf("AwaitBootstrap: %v", err)
	}
	if status.CompletedAt == "" {
		t.Fatal("the status does not carry the timestamp the host wrote")
	}
	if runner.polls != 4 {
		t.Fatalf("probes = %d, want 4", runner.polls)
	}
}

func TestGateRefusesAPathThatIsNotOneShellWord(t *testing.T) {
	t.Parallel()
	runner := &sentinelRunner{}
	for name, sentinel := range map[string]string{
		"relative":      "var/lib/fleet/bootstrap-complete",
		"with a space":  "/var/lib/fleet/bootstrap complete",
		"with a quote":  "/var/lib/fleet/bootstrap'; id; '",
		"with a dollar": "/var/lib/fleet/$HOME/bootstrap-complete",
	} {
		if _, err := ssm.NewBootstrapGate(ssm.BootstrapConfig{Runner: runner, Sentinel: sentinel}); err == nil {
			t.Fatalf("%s: NewBootstrapGate accepted %q", name, sentinel)
		}
	}
	if _, err := ssm.NewBootstrapGate(ssm.BootstrapConfig{}); err == nil {
		t.Fatal("NewBootstrapGate accepted a nil transport")
	}
	if _, err := ssm.NewBootstrapGate(ssm.BootstrapConfig{
		Runner: runner, Timeout: 10 * time.Second, ProbeTimeout: time.Minute,
	}); err == nil {
		t.Fatal("NewBootstrapGate accepted a probe timeout longer than the wait")
	}
}
