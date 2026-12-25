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

func deployRequest() ports.DeployRequest {
	return ports.DeployRequest{
		HostID:     "host-0001",
		Name:       hostName,
		Profile:    "rex",
		FlakeRef:   flakeRef,
		InstanceID: instanceID,
	}
}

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
		"bootstrap-dir",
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

	grantAt := indexOf(t, runner.steps(), "operator-grant")
	restartAt := indexOf(t, runner.steps(), "serve-restart")
	if grantAt > restartAt {
		t.Fatalf("the operator grant came after the Serve restart: %v", runner.steps())
	}

	activate := argvOf(runner.programFor(t, "activate", 0))
	if !contains(activate, "runuser") || !contains(activate, account) {
		t.Fatalf("activation argv does not run as %s: %v", account, activate)
	}

	if got, want := strings.Join(argvOf(runner.programFor(t, "operator-grant", 0)), " "), "tailscale set --operator="+account; got != want {
		t.Fatalf("operator grant = %q, want %q", got, want)
	}
	for _, step := range []string{"serve-daemon-reload", "serve-enable", "serve-restart", "serve-poll"} {
		argv := argvOf(runner.programFor(t, step, 0))
		if !contains(argv, "--user") || !contains(argv, account+"@.host") {
			t.Fatalf("%s argv does not address the account's user manager: %v", step, argv)
		}
	}

	assertArgvOnly(t, runner)
}

func TestDeployActivatesWithBootstrapAtThePinnedRevision(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err != nil {
		t.Fatalf("DeployProfile: %v", err)
	}

	mkdir := argvOf(runner.programFor(t, "bootstrap-dir", 0))
	wantMkdir := []string{"install", "-d", "-m", "0755", ssm.DefaultBootstrapScriptDir}
	if !equalArgv(mkdir, wantMkdir) {
		t.Fatalf("bootstrap directory argv = %q, want one the account can enter: %q", mkdir, wantMkdir)
	}
	fetch := argvOf(runner.programFor(t, "fetch-bootstrap", 0))
	wantFetch := []string{"curl", "-fsSL", "--proto", "=https", "-o", bootstrapPath, bootstrapURL}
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

	if got, want := runner.timeoutFor(t, "activate"), time.Duration(ssm.DeployCommandTimeoutSeconds)*time.Second; got != want {
		t.Fatalf("activation timeout = %s, want the deploy bound %s", got, want)
	}
	if got := runner.timeoutFor(t, "fetch-bootstrap"); got != time.Minute {
		t.Fatalf("bootstrap fetch timeout = %s, want the configured command bound %s", got, time.Minute)
	}

	for _, program := range runner.programs() {
		for _, banned := range []string{"nixos.org/nix/" + "install", "install." + "determinate", "nix-" + "installer", "nix-community/home-manager", "'switch'"} {
			if strings.Contains(program, banned) {
				t.Fatalf("a deploy program carries %q outside bootstrap.sh: %q", banned, program)
			}
		}
	}
}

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

func TestDeployRetryAfterPartialActivationDoesNotRebuildTheProfile(t *testing.T) {
	t.Parallel()
	runner := healthyProfile()
	logger := &fakes.Logger{}
	deployer := newDeployer(t, runner, onlineAgent(), logger)

	runner.answer("serve-restart", func(ports.SSMRunRequest) (ports.SSMRunResult, error) {
		return ports.SSMRunResult{Status: "Failed", ExitCode: 1, Stderr: "Job for rex-serve.service failed"}, nil
	})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err == nil {
		t.Fatal("the first attempt reported success with Serve failing")
	}
	if runner.switchCalls != 1 {
		t.Fatalf("switch calls after the first attempt = %d, want 1", runner.switchCalls)
	}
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
		t.Fatalf("record commands = %d, want 2 (the first attempt only): the retry must not rewrite the record", got)
	}
	if !logged(logger, "host.deploy.adopted") {
		t.Fatalf("the retry did not log that it adopted the existing deployment: %v", logger.Lines())
	}
}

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
	if !strings.Contains(domain.SanitizeMessage(err.Error()), "activate the profile") {
		t.Fatalf("the error does not name the failing step: %v", err)
	}
}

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

const repoBootstrapScript = "../../../../../scripts/bootstrap.sh"

func readBootstrapScript(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Clean(repoBootstrapScript))
	if err != nil {
		t.Fatalf("read scripts/bootstrap.sh: %v", err)
	}
	return string(raw)
}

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

func TestDeployRebuildsWhenTheRecordAndTheLiveBinaryDisagree(t *testing.T) {
	t.Parallel()
	runner := deployedProfile()
	runner.rexPath = olderRexStorePath
	deployer := newDeployer(t, runner, onlineAgent(), &fakes.Logger{})
	if _, err := deployer.DeployProfile(context.Background(), deployRequest()); err != nil {
		t.Fatalf("DeployProfile: %v", err)
	}
	if runner.switchCalls != 1 {
		t.Fatalf("switch calls = %d, want 1: a record that does not match the live binary is not an adoption", runner.switchCalls)
	}
}
