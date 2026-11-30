package ssm_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/ssm"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/testsupport/fakes"
)

const (
	// A stand-in age identity, never a real key. The header line is the shape
	// age-keygen writes, which is what the host program asserts; the body is not
	// key-shaped on purpose, so no scanner mistakes the fixture for custody
	// material.
	fakeAgeKeyBody   = "identity-body-not-a-key"
	fakeAgeKey       = "# created: 2026-11-30T00:00:00Z\n# public key: age1fakefakefakefakefakefakefakefakefakefakefakefakefakef\n" + fakeAgeKeyBody + "\n"
	fakeAgeKeyRef    = "bao:secret/data/fleet/sops-age-key"
	sopsKeyPath      = "/home/ubuntu/.config/sops/age/keys.txt"
	sopsKeyOwner     = "ubuntu"
	sopsParameterPre = "/fleet/enroll/" + hostName + "/" + nonce + "-sops-age-key"
)

// recordingRunner models SSM Run Command without running the program: the sops
// program is GNU userland (`stat -c`, `chown`), so executing it belongs on the
// host, and what a unit test can prove offline is what the program contains and
// what the adapter does around it. The enrollment program keeps its own
// script-running fake (fakes_test.go).
type recordingRunner struct {
	requests []ports.SSMRunRequest
	// stdout answers call i from stdout[i]; an empty list answers every call with
	// empty output.
	stdout []string
	// failAt makes that call fail at the transport.
	failAt int
}

var _ ports.SSMRunner = (*recordingRunner)(nil)

func (r *recordingRunner) RunCommand(_ context.Context, req ports.SSMRunRequest) (ports.SSMRunResult, error) {
	index := len(r.requests)
	r.requests = append(r.requests, req)
	if r.failAt != 0 && index == r.failAt-1 {
		return ports.SSMRunResult{}, errors.New("ssm: invocation did not succeed")
	}
	result := ports.SSMRunResult{
		InstanceID: req.InstanceID,
		Comment:    req.Comment,
		Status:     "Success",
	}
	if index < len(r.stdout) {
		result.Stdout = r.stdout[index]
	}
	return result, nil
}

// sopsFixture is one delivery's collaborators.
type sopsFixture struct {
	params *fakeParameters
	runner *recordingRunner
	source *fakes.Secrets
	logger *fakes.Logger
}

func newSopsFixture() *sopsFixture {
	return &sopsFixture{
		params: &fakeParameters{},
		runner: &recordingRunner{},
		source: fakes.NewSecrets(map[string]string{fakeAgeKeyRef: fakeAgeKey}),
		logger: &fakes.Logger{},
	}
}

func (f *sopsFixture) deliverer(t *testing.T) *ssm.SopsKeyDeliverer {
	t.Helper()
	deliverer, err := ssm.NewSopsKeyDeliverer(ssm.SopsKeyConfig{
		Runner:          f.runner,
		Parameters:      f.params,
		Source:          f.source,
		Ref:             fakeAgeKeyRef,
		ParameterPrefix: domain.ApprovedEnrollmentParameterPrefix,
		Region:          domain.ApprovedAWSRegion,
		Path:            sopsKeyPath,
		Owner:           sopsKeyOwner,
		Nonce:           func() (string, error) { return nonce, nil },
		Logger:          f.logger,
	})
	if err != nil {
		t.Fatalf("NewSopsKeyDeliverer: %v", err)
	}
	return deliverer
}

// TestSopsKeyIsDeliveredThroughOneSecureParameterAndOneCommand is the mechanism:
// the identity is read from the secret store, stored as a SecureString under the
// host's own prefix, delivered by one Run Command that carries the parameter NAME,
// and the parameter is deleted again.
func TestSopsKeyIsDeliveredThroughOneSecureParameterAndOneCommand(t *testing.T) {
	t.Parallel()
	f := newSopsFixture()
	if err := f.deliverer(t).Deliver(context.Background(), "host-0001", hostName, instanceID); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	if refs := f.source.Refs(); len(refs) != 1 || refs[0] != fakeAgeKeyRef {
		t.Fatalf("secret reads = %v, want exactly the fleet identity reference", refs)
	}
	if len(f.params.puts) != 1 || f.params.puts[0].Name != sopsParameterPre {
		t.Fatalf("parameter writes = %+v, want one at %q", f.params.puts, sopsParameterPre)
	}
	if len(f.params.values) != 1 || f.params.values[0] != fakeAgeKey {
		t.Fatalf("the parameter does not carry the fleet identity")
	}
	if len(f.runner.requests) != 1 {
		t.Fatalf("run commands = %d, want 1", len(f.runner.requests))
	}
	command := f.runner.requests[0]
	if command.InstanceID != instanceID || command.Comment != instanceID {
		t.Fatalf("command is addressed by %q/%q, want the instance id as address and correlation token",
			command.InstanceID, command.Comment)
	}
	// The program's contract, asserted on the text the host would run.
	for _, required := range []string{
		"set +x",
		"umask 077",
		sopsParameterPre,
		sopsKeyPath,
		"OWNER='" + sopsKeyOwner + "'",
		`chown "$OWNER":"$OWNER"`,
		"chmod 400",
		`install -d -m 0700 -o "$OWNER" -g "$OWNER"`,
		`stat -c '%a %U'`,
		"grep -q '^# public key: age1'",
		"--with-decryption",
	} {
		if !strings.Contains(command.Command, required) {
			t.Fatalf("host command is missing %q", required)
		}
	}
	// And the parameter is gone again.
	if len(f.params.deletes) != 1 || f.params.deletes[0] != sopsParameterPre {
		t.Fatalf("parameter deletions = %v, want exactly %q", f.params.deletes, sopsParameterPre)
	}
}

// TestSopsKeyValueNeverReachesTheCommandOrTheLogs is the reason the identity
// travels through Parameter Store: SSM keeps the command text, the comment, and
// the invocation output, so none of them may carry a private key.
func TestSopsKeyValueNeverReachesTheCommandOrTheLogs(t *testing.T) {
	t.Parallel()
	f := newSopsFixture()
	if err := f.deliverer(t).Deliver(context.Background(), "host-0001", hostName, instanceID); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	for i, call := range f.runner.requests {
		if strings.Contains(call.Command, fakeAgeKeyBody) {
			t.Fatalf("command %d carries the private key", i)
		}
		if strings.Contains(call.Comment, fakeAgeKeyBody) {
			t.Fatalf("command %d carries the key in its comment", i)
		}
		if !strings.Contains(call.Command, sopsParameterPre) {
			t.Fatalf("command %d carries no parameter path, so history would hold nothing useful", i)
		}
	}
	for _, line := range f.logger.Lines() {
		if strings.Contains(line, fakeAgeKeyBody) {
			t.Fatalf("a log line carries the key: %q", line)
		}
	}
	if len(f.logger.Lines()) == 0 {
		t.Fatalf("delivery logged nothing: the step must be visible in the job's log")
	}
}

// TestSopsKeyParameterIsDeletedOnFailure covers the cleanup path. A parameter that
// outlived a failed delivery would be a live private key sitting in the store.
func TestSopsKeyParameterIsDeletedOnFailure(t *testing.T) {
	t.Parallel()
	f := newSopsFixture()
	f.runner.failAt = 1
	if err := f.deliverer(t).Deliver(context.Background(), "host-0001", hostName, instanceID); err == nil {
		t.Fatalf("a failed host command was reported as success")
	}
	if len(f.params.deletes) != 1 || f.params.deletes[0] != sopsParameterPre {
		t.Fatalf("parameter deletions = %v, want exactly %q on the failure path", f.params.deletes, sopsParameterPre)
	}
}

// TestSopsKeyDeliveryFailsWhenTheSecretIsUnreadable: an unreadable identity is an
// error, never a warning, because the host cannot decrypt its profile without it.
func TestSopsKeyDeliveryFailsWhenTheSecretIsUnreadable(t *testing.T) {
	t.Parallel()
	f := newSopsFixture()
	f.source.FailWith(errors.New("openbao: read: status 403"))
	if err := f.deliverer(t).Deliver(context.Background(), "host-0001", hostName, instanceID); err == nil {
		t.Fatalf("an unreadable fleet identity was reported as success")
	}
	if len(f.params.puts) != 0 || len(f.runner.requests) != 0 {
		t.Fatalf("a failed read still wrote a parameter or ran a command: writes=%d commands=%d",
			len(f.params.puts), len(f.runner.requests))
	}
}

// TestSopsKeyPathMustBeTheLoginAccountsHome keeps the file where sops-nix reads
// it: an identity in the Nix store is world-readable, one under /run is gone at
// the next boot, and one outside the home is unreadable to the activation.
func TestSopsKeyPathMustBeTheLoginAccountsHome(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		"/run/sops/keys.txt",
		"/nix/store/xxx-keys.txt",
		"relative/keys.txt",
		"/home/ubuntu/../root/keys.txt",
		"/home/ubuntu/with space/keys.txt",
	} {
		if err := ssm.ValidateSopsKeyPath(path); err == nil {
			t.Fatalf("path %q was accepted", path)
		}
	}
	if err := ssm.ValidateSopsKeyPath(sopsKeyPath); err != nil {
		t.Fatalf("the approved path was refused: %v", err)
	}
}

// TestSopsKeyDelivererRefusesAHalfWiredConfiguration keeps a delivery without a
// transport or a source from starting: both would fail on the first host instead.
func TestSopsKeyDelivererRefusesAHalfWiredConfiguration(t *testing.T) {
	t.Parallel()
	complete := func() ssm.SopsKeyConfig {
		return ssm.SopsKeyConfig{
			Runner:          &recordingRunner{},
			Parameters:      &fakeParameters{},
			Source:          fakes.NewSecrets(nil),
			Ref:             fakeAgeKeyRef,
			ParameterPrefix: domain.ApprovedEnrollmentParameterPrefix,
			Region:          domain.ApprovedAWSRegion,
			Path:            sopsKeyPath,
			Owner:           sopsKeyOwner,
			Logger:          &fakes.Logger{},
		}
	}
	if _, err := ssm.NewSopsKeyDeliverer(complete()); err != nil {
		t.Fatalf("the complete configuration was refused: %v", err)
	}
	cases := map[string]func(*ssm.SopsKeyConfig){
		"no runner":             func(c *ssm.SopsKeyConfig) { c.Runner = nil },
		"no parameter store":    func(c *ssm.SopsKeyConfig) { c.Parameters = nil },
		"no secret source":      func(c *ssm.SopsKeyConfig) { c.Source = nil },
		"no logger":             func(c *ssm.SopsKeyConfig) { c.Logger = nil },
		"no reference":          func(c *ssm.SopsKeyConfig) { c.Ref = "" },
		"no prefix":             func(c *ssm.SopsKeyConfig) { c.ParameterPrefix = "" },
		"shell in the owner":    func(c *ssm.SopsKeyConfig) { c.Owner = "root; rm -rf /" },
		"path outside the home": func(c *ssm.SopsKeyConfig) { c.Path = "/etc/sops/keys.txt" },
	}
	for name, mutate := range cases {
		cfg := complete()
		mutate(&cfg)
		if _, err := ssm.NewSopsKeyDeliverer(cfg); err != nil {
			continue
		}
		t.Fatalf("%s was accepted", name)
	}
}

// TestEnrollmentDeliversTheFleetIdentityAfterTheJoin wires the two steps: the
// enrollment key first, the fleet sops identity second, so the profile switch that
// needs the identity has it.
func TestEnrollmentDeliversTheFleetIdentityAfterTheJoin(t *testing.T) {
	t.Parallel()
	params := &fakeParameters{}
	runner := &recordingRunner{stdout: []string{nodeStatusJSON}}
	logger := &fakes.Logger{}
	source := fakes.NewSecrets(map[string]string{fakeAgeKeyRef: fakeAgeKey})
	sopsKeys, err := ssm.NewSopsKeyDeliverer(ssm.SopsKeyConfig{
		Runner:          runner,
		Parameters:      params,
		Source:          source,
		Ref:             fakeAgeKeyRef,
		ParameterPrefix: domain.ApprovedEnrollmentParameterPrefix,
		Region:          domain.ApprovedAWSRegion,
		Path:            sopsKeyPath,
		Owner:           sopsKeyOwner,
		Nonce:           func() (string, error) { return nonce, nil },
		Logger:          logger,
	})
	if err != nil {
		t.Fatalf("NewSopsKeyDeliverer: %v", err)
	}
	enroller, err := ssm.NewEnroller(ssm.EnrollConfig{
		Runner:     runner,
		Parameters: params,
		Agent:      onlineAgent(),
		Minter:     fakes.NewMinter(fakeAuthKey),
		Nonce:      func() (string, error) { return nonce, nil },
		SopsKeys:   sopsKeys,
		Logger:     logger,
	})
	if err != nil {
		t.Fatalf("NewEnroller: %v", err)
	}
	req := ports.EnrollRequest{
		HostID:     "host-0001",
		Name:       hostName,
		InstanceID: instanceID,
		Profile:    "rex",
		TailnetTag: domain.ApprovedTailnetTag,
		KeyPolicy:  approvedPolicy(),
	}
	if _, err := enroller.Enroll(context.Background(), req); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if len(runner.requests) != 2 {
		t.Fatalf("run commands = %d, want 2 (join, then the sops identity)", len(runner.requests))
	}
	join, identity := runner.requests[0], runner.requests[1]
	if !strings.Contains(join.Command, `--auth-key="file:$KEY"`) {
		t.Fatalf("the first command is not the tailnet join")
	}
	if !strings.Contains(identity.Command, sopsParameterPre) {
		t.Fatalf("the second command is not the sops identity delivery")
	}
	// Two parameters were written and both were deleted: the enrollment key first,
	// then the identity.
	if len(params.puts) != 2 || len(params.deletes) != 2 {
		t.Fatalf("parameter writes/deletions = %d/%d, want 2/2", len(params.puts), len(params.deletes))
	}
	if params.puts[1].Name != sopsParameterPre {
		t.Fatalf("the second parameter is %q, want the sops identity's", params.puts[1].Name)
	}
}
