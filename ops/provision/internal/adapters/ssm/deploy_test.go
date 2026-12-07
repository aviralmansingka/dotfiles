package ssm_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/ssm"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/testsupport/fakes"
)

// deployRequest is one fully resolved deploy: addressed by instance id, aimed at a
// fully qualified flake target.
func deployRequest() ports.DeployRequest {
	return ports.DeployRequest{
		HostID:     "host-0001",
		Name:       hostName,
		Profile:    "rex",
		FlakeRef:   flakeRef,
		InstanceID: instanceID,
	}
}

// newDeployer builds the adapter against a scripted host.
func newDeployer(t *testing.T, runner *profileRunner, agent ports.SSMAgentProbe, logger ports.Logger) *ssm.Deployer {
	t.Helper()
	deployer, err := ssm.NewDeployer(ssm.DeployConfig{
		Runner:         runner,
		Agent:          agent,
		Logger:         logger,
		PollInterval:   time.Millisecond,
		ServeDeadline:  200 * time.Millisecond,
		CommandTimeout: time.Minute,
	})
	if err != nil {
		t.Fatalf("NewDeployer: %v", err)
	}
	return deployer
}

// TestDeployActivatesTheProfileInTheOrderTheProfileNeeds is the happy path, stated
// as the property that matters: the grant comes before Serve is touched, Serve is
// enabled and restarted after the profile is activated, and the host's own resolved
// revision is what is reported.
func TestDeployActivatesTheProfileInTheOrderTheProfileNeeds(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	logger := &fakes.Logger{}
	deployer := newDeployer(t, runner, onlineAgent(), logger)

	result, err := deployer.DeployProfile(context.Background(), deployRequest())
	if err != nil {
		t.Fatalf("DeployProfile: %v", err)
	}
	if result.FlakeRevision != deployRevision {
		t.Fatalf("flake revision = %q, want the revision the host resolved %q", result.FlakeRevision, deployRevision)
	}
	if want := "https://rex-1.tail1234.ts.net"; result.RexURL != want {
		t.Fatalf("rex url = %q, want %q", result.RexURL, want)
	}

	want := []string{
		"recorded-deploy",
		"fetch-bootstrap",
		"activate",
		"flake-metadata",
		"rex-path",
		"record-deploy",
		"record-deploy",
		"operator-grant",
		"serve-daemon-reload",
		"serve-enable",
		"serve-restart",
		"serve-poll",
		"serve-status",
	}
	if got := runner.steps(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("steps = %v, want %v", got, want)
	}

	// The grant precedes every Serve call: without it the Serve unit fails, which is
	// the module's own documented operator step.
	grantAt := indexOf(t, runner.steps(), "operator-grant")
	restartAt := indexOf(t, runner.steps(), "serve-restart")
	if grantAt > restartAt {
		t.Fatalf("the operator grant came after the Serve restart: %v", runner.steps())
	}

	// The activation runs as the profile's account. Its exact argv is pinned by
	// TestDeployActivatesWithBootstrapAtThePinnedRevision.
	activate := argvOf(runner.programFor(t, "activate", 0))
	if !contains(activate, "runuser") || !contains(activate, account) {
		t.Fatalf("activation argv does not run as %s: %v", account, activate)
	}

	// The grant is the exact command the module documents.
	if got, want := strings.Join(argvOf(runner.programFor(t, "operator-grant", 0)), " "), "tailscale set --operator="+account; got != want {
		t.Fatalf("operator grant = %q, want %q", got, want)
	}
	// Every user-unit call is addressed to the account's own manager: a run-command
	// has no session, so `--user` alone would reach nothing.
	for _, step := range []string{"serve-daemon-reload", "serve-enable", "serve-restart", "serve-poll"} {
		argv := argvOf(runner.programFor(t, step, 0))
		if !contains(argv, "--user") || !contains(argv, account+"@.host") {
			t.Fatalf("%s argv does not address the account's user manager: %v", step, argv)
		}
	}

	// No program carries anything a shell could read as syntax.
	assertArgvOnly(t, runner)
}

// TestDeployActivatesWithBootstrapAtThePinnedRevision pins the whole activation:
// the host fetches scripts/bootstrap.sh from the pinned commit, then runs exactly
// that script, as the account, with profile fleet and the pinned reference. No
// other Nix install or switch command exists in this adapter, so both argvs are
// asserted for equality, not for a substring.
func TestDeployActivatesWithBootstrapAtThePinnedRevision(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err != nil {
		t.Fatalf("DeployProfile: %v", err)
	}

	fetch := argvOf(runner.programFor(t, "fetch-bootstrap", 0))
	wantFetch := []string{"curl", "-fsSL", "--proto", "=https", "--create-dirs", "-o", bootstrapPath, bootstrapURL}
	if !equalArgv(fetch, wantFetch) {
		t.Fatalf("bootstrap fetch argv = %q, want %q", fetch, wantFetch)
	}

	activate := argvOf(runner.programFor(t, "activate", 0))
	wantActivate := []string{
		"runuser", "-u", account, "--", "env",
		"HOME=" + home, "USER=" + account, "LOGNAME=" + account,
		"sh", bootstrapPath, "fleet", flakeRef,
	}
	if !equalArgv(activate, wantActivate) {
		t.Fatalf("activation argv = %q, want exactly bootstrap.sh, profile fleet and the pinned revision: %q", activate, wantActivate)
	}

	// The activation carries the long control-plane bound; the fetch the short one.
	if got, want := runner.timeoutFor(t, "activate"), time.Duration(ssm.DeployCommandTimeoutSeconds)*time.Second; got != want {
		t.Fatalf("activation timeout = %s, want the deploy bound %s", got, want)
	}
	if got := runner.timeoutFor(t, "fetch-bootstrap"); got != time.Minute {
		t.Fatalf("bootstrap fetch timeout = %s, want the configured command bound %s", got, time.Minute)
	}

	// Nothing else installs Nix or switches a profile. The installer names are
	// split because a repository check forbids them anywhere under ops/provision.
	for _, program := range runner.programs() {
		for _, banned := range []string{"nixos.org/nix/" + "install", "install." + "determinate", "nix-" + "installer", "nix-community/home-manager", "'switch'"} {
			if strings.Contains(program, banned) {
				t.Fatalf("a deploy program carries %q outside bootstrap.sh: %q", banned, program)
			}
		}
	}
}

// TestDeployResolvesTheFlakeWithoutTheAttributeFragment is the regression test for
// the live-run defect of 2026-11-27: the deploy handed the whole catalog reference
// -- fragment included -- to `nix flake metadata`, which resolves a flake and
// refuses a fragment, so every job died at DeployProfile with `unexpected fragment
// 'homeConfigurations...' in flake reference`. Activation is now always
// bootstrap.sh with the fleet profile, so the catalog reference carries no
// fragment at all: a reference that still has one is refused before any remote
// command runs, and an accepted one reaches the resolution and bootstrap.sh
// verbatim, with no `#` in either argv.
func TestDeployResolvesTheFlakeWithoutTheAttributeFragment(t *testing.T) {
	t.Parallel()
	for _, fragment := range []string{"#homeConfigurations.rex.activationPackage", "#fleet"} {
		runner := healthyProfile()
		agent := onlineAgent()
		deployer := newDeployer(t, runner, agent, &fakes.Logger{})
		req := deployRequest()
		req.FlakeRef = flakeRef + fragment
		_, err := deployer.DeployProfile(context.Background(), req)
		if err == nil || !strings.Contains(err.Error(), "carries a fragment") {
			t.Fatalf("a reference with fragment %q was not refused as a fragment: %v", fragment, err)
		}
		if got := len(runner.steps()); got != 0 || agent.calls != 0 {
			t.Fatalf("the deploy reached the host before refusing a fragment (%d commands, %d agent calls): %v", got, agent.calls, runner.steps())
		}
	}

	runner := healthyProfile()
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err != nil {
		t.Fatalf("DeployProfile: %v", err)
	}
	for _, step := range []string{"flake-metadata", "activate"} {
		argv := argvOf(runner.programFor(t, step, 0))
		for _, arg := range argv {
			if strings.Contains(arg, "#") {
				t.Fatalf("the %s argv carries a fragment in %q: `nix flake metadata` refuses one, and bootstrap.sh adds its own (argv %v)", step, arg, argv)
			}
		}
		if !contains(argv, flakeRef) {
			t.Fatalf("the %s argv does not name the flake target %q: %v", step, flakeRef, argv)
		}
	}
}

// TestDeployCarriesTheQueryByteIntactInOneArgument is the deploy-side half of the
// `?` regression (the render-side half is TestCommandRenderAcceptsAFlakeReference):
// the catalog pins its revision as a `?rev=` query, and a safe set without `?`
// refused every deploy. The pinned reference must reach the activation and the
// resolution as one quoted word, query included.
func TestDeployCarriesTheQueryByteIntactInOneArgument(t *testing.T) {
	t.Parallel()
	if !strings.Contains(flakeRef, "?rev="+deployRevision) {
		t.Fatalf("the test reference %q carries no ?rev= query, so this test proves nothing", flakeRef)
	}
	runner := healthyProfile()
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err != nil {
		t.Fatalf("DeployProfile: %v", err)
	}
	for _, step := range []string{"activate", "flake-metadata"} {
		program := runner.programFor(t, step, 0)
		if !strings.HasSuffix(program, " '"+flakeRef+"'\n") {
			t.Fatalf("the %s program does not end with %q as one quoted word: %q", step, flakeRef, program)
		}
		argv := argvOf(program)
		if argv[len(argv)-1] != flakeRef {
			t.Fatalf("the %s program's last argument is %q, want %q", step, argv[len(argv)-1], flakeRef)
		}
	}
}

// TestDeployRunsBootstrapBeforeTheFirstNixCommand guards the live-run defect of
// 2026-11-26 where the fix now lives. The upstream installer rewrites
// /etc/nix/nix.conf with only `build-users-group`, and the worker's
// `nix flake metadata` then died with `experimental Nix feature 'nix-command' is
// disabled`. cloud-init used to install Nix and carry the guarded restore; now
// scripts/bootstrap.sh installs Nix and owns the restore, so the guard is two
// facts that must both hold:
//
//  1. bootstrap.sh runs before any nix command the deploy issues itself, so the
//     restore has happened before `nix flake metadata`;
//  2. bootstrap.sh still restores the feature line after its installer, behind a
//     grep guard (a duplicate scalar setting is itself a Nix error), and proves it
//     with a network-free `nix eval`.
func TestDeployRunsBootstrapBeforeTheFirstNixCommand(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err != nil {
		t.Fatalf("DeployProfile: %v", err)
	}
	steps := runner.steps()
	activate := indexOf(t, steps, "activate")
	for i, program := range runner.programs() {
		if i < activate && contains(argvOf(program), "nix") {
			t.Fatalf("step %q runs nix before bootstrap.sh restored nix.conf (steps %v)", steps[i], steps)
		}
	}
	if !contains(argvOf(runner.programFor(t, "activate", 0)), bootstrapPath) {
		t.Fatal("the activation does not run bootstrap.sh, the script that owns the nix.conf restore")
	}

	script := readBootstrapScript(t)
	lines := strings.Split(script, "\n")
	installer := lineIndex(t, lines, `sh "$tmp/nix-install.sh" --daemon --yes`)
	guard := lineIndex(t, lines, `if ! grep -q '^experimental-features' "$NIX_CONF"`)
	appendAt := lineIndex(t, lines, `"experimental-features = $NIX_FEATURES" | as_root tee -a "$NIX_CONF"`)
	proof := lineIndex(t, lines, `test "$(nix eval --expr 1 --json)" = "1"`)
	if !(installer < guard && guard < appendAt && appendAt < proof) {
		t.Fatalf("bootstrap.sh restore order is installer %d, guard %d, append %d, proof %d; want installer < guard < append < proof",
			installer+1, guard+1, appendAt+1, proof+1)
	}
	if !strings.Contains(script, `NIX_FEATURES="nix-command flakes"`) {
		t.Fatal("bootstrap.sh no longer restores `nix-command flakes`, the features flake metadata needs")
	}
}

// TestDeployRecordsTheRevisionItResolved proves the deployment record is written
// once, named by the revision, and pointing at the binary that revision installed.
func TestDeployRecordsTheRevisionItResolved(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err != nil {
		t.Fatalf("DeployProfile: %v", err)
	}
	link := argvOf(runner.programFor(t, "record-deploy", 1))
	if got, want := strings.Join(link, " "), "ln -sfn "+rexStorePath+" "+deployedRoot+"/"+deployRevision; got != want {
		t.Fatalf("deployment record = %q, want %q", got, want)
	}
}

// TestDeployFailsClosedWithoutAnAddress says the fail-closed rule at its sharpest:
// there is no transport in this service but the control plane, so a request with no
// instance id, no host id, no profile, or a local flake target refuses before a
// single remote call and before even asking the agent.
func TestDeployFailsClosedWithoutAnAddress(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*ports.DeployRequest){
		"no instance id": func(req *ports.DeployRequest) { req.InstanceID = "" },
		"bad instance id": func(req *ports.DeployRequest) {
			req.InstanceID = "rex-1.mumbai.example"
		},
		"no host id":  func(req *ports.DeployRequest) { req.HostID = "" },
		"no profile":  func(req *ports.DeployRequest) { req.Profile = "" },
		"bad name":    func(req *ports.DeployRequest) { req.Name = "REX;id" },
		"no flake":    func(req *ports.DeployRequest) { req.FlakeRef = "" },
		"local flake": func(req *ports.DeployRequest) { req.FlakeRef = ".#fleet" },
		"not github": func(req *ports.DeployRequest) {
			req.FlakeRef = "git+https://gitlab.com/aviralmansingka/dotfiles?rev=" + deployRevision
		},
	}
	for name, mutate := range cases {
		mutate := mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runner := healthyProfile()
			agent := onlineAgent()
			deployer := newDeployer(t, runner, agent, &fakes.Logger{})
			req := deployRequest()
			mutate(&req)
			if _, err := deployer.DeployProfile(context.Background(), req); err == nil {
				t.Fatal("the deploy accepted a request it cannot address")
			}
			if got := len(runner.steps()); got != 0 {
				t.Fatalf("the deploy ran %d remote commands before refusing: %v", got, runner.steps())
			}
			if agent.calls != 0 {
				t.Fatalf("the deploy asked the control plane about the agent %d times before refusing", agent.calls)
			}
		})
	}
}

// TestDeployRefusesARelativeFlakeTargetWithTheFix: the catalog's `.#...` target is
// written for a deploy run inside a checkout. A host has none, so the refusal has to
// say what to set instead of leaving an operator with a Nix error from a machine
// they cannot log in to.
func TestDeployRefusesARelativeFlakeTargetWithTheFix(t *testing.T) {
	t.Parallel()
	err := domain.ValidateRemoteFlakeRef(".#fleet")
	if err == nil {
		t.Fatal("a relative flake target was accepted for a remote deploy")
	}
	for _, want := range []string{"git+https://", "?rev="} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal does not name the fix (%q missing): %v", want, err)
		}
	}
}

// TestDeployFailsClosedOnAnUnregisteredAgent: no agent means no command, so the
// deploy must stop before the flake is even resolved.
func TestDeployFailsClosedOnAnUnregisteredAgent(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	agent := &fakeAgent{err: &domain.AgentNotRegisteredError{
		InstanceID: instanceID,
		Waited:     4 * time.Minute,
		PingStatus: "ConnectionLost",
	}}
	deployer := newDeployer(t, runner, agent, &fakes.Logger{})
	_, err := deployer.DeployProfile(context.Background(), deployRequest())
	if err == nil {
		t.Fatal("the deploy accepted a host whose agent never registered")
	}
	var notRegistered *domain.AgentNotRegisteredError
	if !errors.As(err, &notRegistered) {
		t.Fatalf("error = %v, want the agent-not-registered refusal so the job fails permanently", err)
	}
	if got := len(runner.steps()); got != 0 {
		t.Fatalf("the deploy ran %d remote commands with no agent: %v", got, runner.steps())
	}
}

// TestDeployFailsWhenActivationExitsNonZero: a switch that fails is the end of the
// deploy. Nothing is recorded and nothing is published.
func TestDeployFailsWhenActivationExitsNonZero(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	runner.activateExit = 100
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err == nil {
		t.Fatal("the deploy reported success after a failed activation")
	}
	if steps := runner.steps(); !strings.HasSuffix(strings.Join(steps, ","), "activate") {
		t.Fatalf("steps after a failed activation = %v, want the deploy to stop there", steps)
	}
	if got := runner.countStep("record-deploy"); got != 0 {
		t.Fatalf("the deploy recorded %d deployments after a failed activation", got)
	}
	if got := runner.countStep("serve-restart"); got != 0 {
		t.Fatalf("the deploy restarted Serve %d times after a failed activation", got)
	}
}

// TestDeployFailsWhenServeNeverConverges: the poll is bounded, and a unit that
// never reports active fails the deploy with the state it last reported instead of
// hanging until the activity times out.
func TestDeployFailsWhenServeNeverConverges(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	runner.serveStates = []string{"activating"}
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	_, err := deployer.DeployProfile(context.Background(), deployRequest())
	if err == nil {
		t.Fatal("the deploy reported success with rex-serve never active")
	}
	if !strings.Contains(err.Error(), "did not become active") {
		t.Fatalf("error = %v, want a bounded-deadline report", err)
	}
	if runner.countStep("serve-poll") < 2 {
		t.Fatalf("the deploy polled %d times, want a real wait", runner.countStep("serve-poll"))
	}
}

// TestDeployRetryAfterPartialActivationDoesNotRebuildTheProfile is the retry
// property. The first attempt activates the profile and then fails at the Serve
// step; the retry must adopt the deployment record instead of switching the profile
// a second time, because a second switch is another twenty-minute build and a new
// generation for no reason.
func TestDeployRetryAfterPartialActivationDoesNotRebuildTheProfile(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	logger := &fakes.Logger{}
	deployer := newDeployer(t, runner, onlineAgent(), logger)

	// First attempt: the switch succeeds, the record is written, Serve fails.
	runner.answer("serve-restart", func(ports.SSMRunRequest) (ports.SSMRunResult, error) {
		return ports.SSMRunResult{Status: "Failed", ExitCode: 1, Stderr: "Job for rex-serve.service failed"}, nil
	})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err == nil {
		t.Fatal("the first attempt reported success with Serve failing")
	}
	if runner.switchCalls != 1 {
		t.Fatalf("switch calls after the first attempt = %d, want 1", runner.switchCalls)
	}
	// The record the first attempt wrote is what the retry will find.
	runner.recordedRevision = deployRevision
	runner.recordedRexPath = rexStorePath
	runner.answers = nil

	result, err := deployer.DeployProfile(context.Background(), deployRequest())
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if result.FlakeRevision != deployRevision {
		t.Fatalf("retry reported revision %q", result.FlakeRevision)
	}
	if runner.switchCalls != 1 {
		t.Fatalf("switch calls after the retry = %d, want 1: the retry must adopt, not rebuild", runner.switchCalls)
	}
	if got := runner.countStep("record-deploy"); got != 2 {
		// Two calls per write: `mkdir -p` and `ln -sfn`.
		t.Fatalf("record commands = %d, want 2 (the first attempt only): the retry must not rewrite the record", got)
	}
	if !logged(logger, "host.deploy.adopted") {
		t.Fatalf("the retry did not log that it adopted the existing deployment: %v", logger.Lines())
	}
}

// TestDeployKeepsSecretsOutOfErrorsAndLogs: the deploy carries no credential, but a
// host program can print anything at all into stderr, and that text reaches a job
// record. So the error and every log line are sanitized, and a token-shaped value
// from the host never survives.
func TestDeployKeepsSecretsOutOfErrorsAndLogs(t *testing.T) {
	t.Parallel()
	const secret = "tskey-auth-k7Q2F9aZ3xLmN0pQrStU4vWxY"
	runner := healthyProfile()
	runner.answer("activate", func(ports.SSMRunRequest) (ports.SSMRunResult, error) {
		return ports.SSMRunResult{
			Status:   "Failed",
			ExitCode: 1,
			Stderr:   "error: builder failed with auth-key " + secret + " and bearer " + secret,
		}, nil
	})
	logger := &fakes.Logger{}
	deployer := newDeployer(t, runner, onlineAgent(), logger)
	_, err := deployer.DeployProfile(context.Background(), deployRequest())
	if err == nil {
		t.Fatal("the deploy reported success after a failed activation")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("the error carries the host's credential: %v", err)
	}
	for _, line := range logger.Lines() {
		if strings.Contains(line, secret) {
			t.Fatalf("a log line carries the host's credential: %s", line)
		}
	}
	// The sanitized error still names the step, so an operator knows what failed.
	if !strings.Contains(domain.SanitizeMessage(err.Error()), "activate the profile") {
		t.Fatalf("the error does not name the failing step: %v", err)
	}
}

// TestDeployRefusesARevisionThatIsNotACommit: the revision becomes a path segment
// and an argument, so anything but a commit hash is refused before it is used.
func TestDeployRefusesARevisionThatIsNotACommit(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	runner.metadataJSON = `{"revision":"../../etc/passwd"}`
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err == nil {
		t.Fatal("the deploy accepted a revision that is not a commit hash")
	}
	if runner.countStep("record-deploy") != 0 || runner.countStep("serve-restart") != 0 {
		t.Fatalf("the deploy recorded or published an unusable revision: %v", runner.steps())
	}
}

// TestDeployRefusesAFlakeTargetWithNoCommit: a target that resolves to nothing
// cannot be recorded as an immutable revision.
func TestDeployRefusesAFlakeTargetWithNoCommit(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	runner.metadataJSON = `{"revision":"","locked":{}}`
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err == nil {
		t.Fatal("the deploy accepted a flake target with no revision")
	}
	if runner.countStep("record-deploy") != 0 || runner.countStep("serve-restart") != 0 {
		t.Fatalf("the deploy recorded or published without knowing what it deployed: %v", runner.steps())
	}
}

// TestDeployRefusesAResolvedRevisionThatIsNotThePin: the record is named by the
// revision the host resolved, and that has to be the commit bootstrap.sh was
// fetched from. A host that resolves anything else is refused before a record.
func TestDeployRefusesAResolvedRevisionThatIsNotThePin(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	runner.resolvedRevision = otherRevision
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	_, err := deployer.DeployProfile(context.Background(), deployRequest())
	if err == nil || !strings.Contains(err.Error(), "pins") {
		t.Fatalf("error = %v, want a refusal naming the pin", err)
	}
	if runner.countStep("record-deploy") != 0 {
		t.Fatalf("the deploy recorded a revision that is not the pin: %v", runner.steps())
	}
}

// TestDeployFetchFailureStopsBeforeTheActivation: a pinned commit that is not on
// the remote fails at the bootstrap.sh fetch, and nothing on the host changes.
func TestDeployFetchFailureStopsBeforeTheActivation(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	runner.answer("fetch-bootstrap", func(ports.SSMRunRequest) (ports.SSMRunResult, error) {
		return ports.SSMRunResult{Status: "Failed", ExitCode: 22, Stderr: "curl: (22) The requested URL returned error: 404"}, nil
	})
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err == nil {
		t.Fatal("the deploy continued after bootstrap.sh could not be fetched")
	}
	if runner.switchCalls != 0 {
		t.Fatalf("the deploy activated %d times without its bootstrap script", runner.switchCalls)
	}
}

// equalArgv reports whether two argument arrays are identical, element by element.
func equalArgv(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// repoBootstrapScript is scripts/bootstrap.sh in this checkout, relative to this
// package directory (ops/provision/internal/adapters/ssm).
const repoBootstrapScript = "../../../../../scripts/bootstrap.sh"

// readBootstrapScript reads the script the deploy runs on a host.
func readBootstrapScript(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(repoBootstrapScript))
	if err != nil {
		t.Fatalf("read scripts/bootstrap.sh: %v", err)
	}
	return string(raw)
}

// lineIndex returns the index of the single non-comment line holding substr.
func lineIndex(t *testing.T, lines []string, substr string) int {
	t.Helper()
	found := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "#") || !strings.Contains(line, substr) {
			continue
		}
		if found >= 0 {
			t.Fatalf("scripts/bootstrap.sh holds %q on more than one line (%d and %d)", substr, found+1, i+1)
		}
		found = i
	}
	if found < 0 {
		t.Fatalf("scripts/bootstrap.sh is missing %q", substr)
	}
	return found
}

func indexOf(t *testing.T, values []string, want string) int {
	t.Helper()
	for i, value := range values {
		if value == want {
			return i
		}
	}
	t.Fatalf("%q is not in %v", want, values)
	return -1
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func logged(logger *fakes.Logger, msg string) bool {
	for _, line := range logger.Lines() {
		if strings.Contains(line, msg) {
			return true
		}
	}
	return false
}

// TestDeployRebuildsWhenTheRecordAndTheLiveBinaryDisagree: the record alone is not
// permission to skip the switch. A host rolled back to an older generation still has
// the newer record, so adoption needs the live binary to match it — otherwise the
// deploy would adopt a state the readback is about to refuse.
func TestDeployRebuildsWhenTheRecordAndTheLiveBinaryDisagree(t *testing.T) {
	t.Parallel()
	runner := deployedProfile()
	// The record for the requested revision exists, but the account runs something
	// else: somebody switched the profile by hand or rolled it back.
	runner.rexPath = olderRexStorePath
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err != nil {
		t.Fatalf("DeployProfile: %v", err)
	}
	if runner.switchCalls != 1 {
		t.Fatalf("switch calls = %d, want 1: a record that does not match the live binary is not an adoption", runner.switchCalls)
	}
}
