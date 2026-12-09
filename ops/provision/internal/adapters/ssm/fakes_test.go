package ssm_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/ssm"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/testsupport/fakes"
)

const (
	instanceID    = "i-0123456789abcdef0"
	otherInstance = "i-0fedcba9876543210"
	hostName      = "rex-1"
	fakeAuthKey   = "tskey-auth-fake-0001"
	nonce         = "9f3c1d2b7a4e50618c9d3e2f1a0b7c4d"
	parameterPath = "/fleet/enroll/" + hostName + "/" + nonce
)

const nodeStatusJSON = `{"Self":{"ID":"nABCDEF123","HostName":"` + hostName + `","Tags":["tag:aws-host"]}}`

type fakeParameters struct {
	puts    []ports.SecureParameterRequest
	deletes []string
	values  []string
	putErr  error
	delErr  error
}

var _ ports.SSMParameterStore = (*fakeParameters)(nil)

func (f *fakeParameters) PutSecureParameter(_ context.Context, req ports.SecureParameterRequest) error {
	if f.putErr != nil {
		return f.putErr
	}
	f.puts = append(f.puts, req)
	f.values = append(f.values, string(req.Value.Bytes()))
	return nil
}

func (f *fakeParameters) DeleteParameter(_ context.Context, name string) error {
	if f.delErr != nil {
		return f.delErr
	}
	f.deletes = append(f.deletes, name)
	return nil
}

type fakeAgent struct {
	status ports.SSMAgentStatus
	err    error
	calls  int
}

var _ ports.SSMAgentProbe = (*fakeAgent)(nil)

func onlineAgent() *fakeAgent {
	return &fakeAgent{status: ports.SSMAgentStatus{
		InstanceID: instanceID,
		PingStatus: "Online",
		Online:     true,
	}}
}

func (f *fakeAgent) AwaitRegistration(_ context.Context, _ string) (ports.SSMAgentStatus, error) {
	f.calls++
	if f.err != nil {
		return ports.SSMAgentStatus{}, f.err
	}
	return f.status, nil
}

type fakeBootstrap struct {
	status ports.BootstrapStatus
	err    error
	calls  int
}

var _ ports.BootstrapGate = (*fakeBootstrap)(nil)

func readyBootstrap() *fakeBootstrap {
	return &fakeBootstrap{status: ports.BootstrapStatus{
		InstanceID:  instanceID,
		Sentinel:    ssm.DefaultBootstrapSentinelPath,
		CompletedAt: "2026-11-30T12:39:15Z",
	}}
}

func (f *fakeBootstrap) AwaitBootstrap(_ context.Context, _ string) (ports.BootstrapStatus, error) {
	f.calls++
	if f.err != nil {
		return ports.BootstrapStatus{}, f.err
	}
	return f.status, nil
}

type fakeHost struct {
	t       *testing.T
	bin     string
	seen    string
	keyPath string

	requests    []ports.SSMRunRequest
	mutate      func(*ports.SSMRunResult)
	failCommand error

	hostStdout    string
	hostStderr    string
	hostExit      int
	awsArgv       string
	tailscaleArgv string
	keyMode       os.FileMode
	keyContent    string
	keyRemoved    bool
}

var _ ports.SSMRunner = (*fakeHost)(nil)

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	bin := t.TempDir()
	seen := t.TempDir()
	if err := os.WriteFile(filepath.Join(seen, "status.json"), []byte(nodeStatusJSON), 0o600); err != nil {
		t.Fatalf("write status fixture: %v", err)
	}
	writeFile(t, filepath.Join(bin, "aws"), `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_SEEN/aws-argv"
case "$*" in
  *"get-parameter"*) printf '%s\n' "$FAKE_KEY" ;;
  *) echo "fake aws: unexpected arguments: $*" >&2; exit 1 ;;
esac
`)
	writeFile(t, filepath.Join(bin, "tailscale"), `#!/bin/sh
printf '%s\n' "$*" >> "$FAKE_SEEN/tailscale-argv"
case "$1" in
  up)
    file=${2#--auth-key=file:}
    ls -l "$file" > "$FAKE_SEEN/key-ls" 2>&1
    cp -p "$file" "$FAKE_SEEN/key-copy" 2>/dev/null || true
    ;;
  status) cat "$FAKE_SEEN/status.json" ;;
  *) echo "fake tailscale: unexpected arguments: $*" >&2; exit 1 ;;
esac
`)
	return &fakeHost{t: t, bin: bin, seen: seen, keyPath: filepath.Join(t.TempDir(), "fleet-enroll.key")}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatalf("write fake binary %s: %v", path, err)
	}
}

func (h *fakeHost) RunCommand(ctx context.Context, req ports.SSMRunRequest) (ports.SSMRunResult, error) {
	h.requests = append(h.requests, req)
	if h.failCommand != nil {
		return ports.SSMRunResult{}, h.failCommand
	}

	result := ports.SSMRunResult{
		InstanceID: req.InstanceID,
		Comment:    req.Comment,
		Status:     "Success",
	}
	h.runScript(ctx, req.Command)

	result.ExitCode = h.hostExit
	result.Stdout = h.hostStdout
	result.Stderr = h.hostStderr
	if h.hostExit != 0 {
		result.Status = "Failed"
	}
	if h.mutate != nil {
		h.mutate(&result)
	}
	return result, nil
}

func (h *fakeHost) runScript(ctx context.Context, script string) {
	script = strings.ReplaceAll(script, ssm.DefaultHostKeyPath, h.keyPath)
	script = replacePathLine(script, h.bin)

	command := exec.CommandContext(ctx, "/bin/sh", "-c", script)
	command.Env = append(os.Environ(),
		"FAKE_SEEN="+h.seen,
		"FAKE_KEY="+fakeAuthKey,
	)
	var stdout, stderr strings.Builder
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()

	h.hostStdout = stdout.String()
	h.hostStderr = stderr.String()
	h.hostExit = 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		h.hostExit = exitErr.ExitCode()
	} else if err != nil {
		h.t.Fatalf("run host script: %v", err)
	}
	if data, readErr := os.ReadFile(filepath.Join(h.seen, "key-copy")); readErr == nil {
		h.keyContent = string(data)
		if info, statErr := os.Stat(filepath.Join(h.seen, "key-copy")); statErr == nil {
			h.keyMode = info.Mode().Perm()
		}
	}
	if data, readErr := os.ReadFile(filepath.Join(h.seen, "aws-argv")); readErr == nil {
		h.awsArgv = string(data)
	}
	if data, readErr := os.ReadFile(filepath.Join(h.seen, "tailscale-argv")); readErr == nil {
		h.tailscaleArgv = string(data)
	}
	_, statErr := os.Stat(h.keyPath)
	h.keyRemoved = os.IsNotExist(statErr)
}

func replacePathLine(script, bin string) string {
	lines := strings.Split(script, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "PATH='") {
			lines[i] = "PATH='" + bin + ":/usr/bin:/bin:/usr/sbin:/sbin'"
			break
		}
	}
	return strings.Join(lines, "\n")
}

type fixture struct {
	params      *fakeParameters
	bootstrap   *fakeBootstrap
	gate        ports.BootstrapGate
	enrollClock *fakeClock
	retryWindow time.Duration
	host        *fakeHost
	minter      *fakes.Minter
	logger      *fakes.Logger
	request     ports.EnrollRequest
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{
		params:    &fakeParameters{},
		bootstrap: readyBootstrap(),
		host:      newFakeHost(t),
		minter:    fakes.NewMinter(fakeAuthKey),
		logger:    &fakes.Logger{},
		request: ports.EnrollRequest{
			HostID:         "host-0001",
			Name:           hostName,
			InstanceID:     instanceID,
			PrivateAddress: "10.0.1.23",
			Profile:        "rex",
			TailnetTag:     "tag:aws-host",
			KeyPolicy:      approvedPolicy(),
		},
	}
}

func (f *fixture) enroller(t *testing.T) *ssm.Enroller {
	t.Helper()
	bootstrap := ports.BootstrapGate(f.bootstrap)
	if f.gate != nil {
		bootstrap = f.gate
	}
	cfg := ssm.EnrollConfig{
		Runner:              f.host,
		Parameters:          f.params,
		Bootstrap:           bootstrap,
		Minter:              f.minter,
		Nonce:               func() (string, error) { return nonce, nil },
		DeliveryRetryWindow: time.Second,
		Logger:              f.logger,
	}
	if f.retryWindow > 0 {
		cfg.DeliveryRetryWindow = f.retryWindow
	}
	if f.enrollClock != nil {
		cfg.Now = f.enrollClock.Now
		cfg.Sleep = f.enrollClock.Sleep
	}
	enroller, err := ssm.NewEnroller(cfg)
	if err != nil {
		t.Fatalf("NewEnroller: %v", err)
	}
	return enroller
}

type fakeExecutor struct {
	calls     []ssm.Command
	respond   func(call int, cmd ssm.Command) (ssm.Result, error)
	readFiles map[string]string
}

var _ ssm.Executor = (*fakeExecutor)(nil)

func (f *fakeExecutor) Exec(_ context.Context, cmd ssm.Command) (ssm.Result, error) {
	index := len(f.calls)
	f.calls = append(f.calls, cmd)
	if f.readFiles == nil {
		f.readFiles = map[string]string{}
	}
	for _, arg := range cmd.Args {
		if path, ok := strings.CutPrefix(arg, "file://"); ok {
			if data, err := os.ReadFile(path); err == nil {
				f.readFiles[path] = string(data)
			}
		}
	}
	if f.respond == nil {
		return ssm.Result{Stdout: "{}"}, nil
	}
	return f.respond(index, cmd)
}

func (f *fakeExecutor) argv(i int) string {
	return strings.Join(f.calls[i].Args, " ")
}
