package ssm_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/ssm"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const (
	deployRevision    = "9f3c1d2b7a4e50618c9d3e2f1a0b7c4d9e8f7a6b"
	otherRevision     = "0a1b2c3d4e5f60718293a4b5c6d7e8f900112233"
	flakeRef          = "git+https://github.com/aviralmansingka/dotfiles?rev=" + deployRevision
	bootstrapURL      = "https://raw.githubusercontent.com/aviralmansingka/dotfiles/" + deployRevision + "/scripts/bootstrap.sh"
	bootstrapPath     = ssm.DefaultBootstrapScriptDir + "/" + deployRevision + ".sh"
	rexStorePath      = "/nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-home-manager-generation/home-path/bin/rex"
	olderRexStorePath = "/nix/store/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb-home-manager-generation/home-path/bin/rex"
	deployedRoot      = ssm.DefaultDeployedRoot
	account           = ssm.DefaultDeployAccount
	home              = "/home/" + account
)

const serveStatusOK = "https://rex-1.tail1234.ts.net (tailnet only)\n|-- / proxy http://127.0.0.1:7297\n"

func configLinks() []string {
	return []string{
		home + "/.config/rex/init.lua",
		home + "/.config/rex/missions.lua",
		home + "/.config/rex/notify-ntfy.lua",
	}
}

type profileRunner struct {
	mu       sync.Mutex
	requests []ports.SSMRunRequest
	budgets  map[string]time.Duration
	answers  map[string]func(req ports.SSMRunRequest) (ports.SSMRunResult, error)

	resolvedRevision string
	recordedRevision string
	recordedRexPath  string
	rexPath          string
	activateExit     int
	serveStates      []string
	serveStatus      string
	unitState        string
	linger           string
	missingLink      string
	linkExit         int
	switchCalls      int
	metadataJSON     string
}

var _ ports.SSMRunner = (*profileRunner)(nil)

func healthyProfile() *profileRunner {
	return &profileRunner{
		resolvedRevision: deployRevision,
		rexPath:          rexStorePath,
		serveStates:      []string{"active"},
		serveStatus:      serveStatusOK,
		unitState:        "active",
		linger:           "Linger=yes",
	}
}

func deployedProfile() *profileRunner {
	runner := healthyProfile()
	runner.recordedRevision = deployRevision
	runner.recordedRexPath = rexStorePath
	return runner
}

func (r *profileRunner) answer(step string, reply func(req ports.SSMRunRequest) (ports.SSMRunResult, error)) {
	if r.answers == nil {
		r.answers = map[string]func(ports.SSMRunRequest) (ports.SSMRunResult, error){}
	}
	r.answers[step] = reply
}

func (r *profileRunner) RunCommand(ctx context.Context, req ports.SSMRunRequest) (ports.SSMRunResult, error) {
	r.mu.Lock()
	r.requests = append(r.requests, req)
	if deadline, ok := ctx.Deadline(); ok {
		if r.budgets == nil {
			r.budgets = map[string]time.Duration{}
		}
		if _, seen := r.budgets[stepOf(req.Comment)]; !seen {
			r.budgets[stepOf(req.Comment)] = time.Until(deadline)
		}
	}
	r.mu.Unlock()

	step := stepOf(req.Comment)
	if reply, ok := r.answers[step]; ok {
		result, err := reply(req)
		if err != nil {
			return ports.SSMRunResult{}, err
		}
		return echo(req, result), nil
	}
	result, err := r.reply(step, req)
	if err != nil {
		return ports.SSMRunResult{}, err
	}
	return echo(req, result), nil
}

func echo(req ports.SSMRunRequest, result ports.SSMRunResult) ports.SSMRunResult {
	result.InstanceID = req.InstanceID
	result.Comment = req.Comment
	return result
}

func (r *profileRunner) reply(step string, req ports.SSMRunRequest) (ports.SSMRunResult, error) {
	argv := argvOf(req.Command)
	switch step {
	case "flake-metadata":
		if r.metadataJSON != "" {
			return ports.SSMRunResult{Status: "Success", Stdout: r.metadataJSON}, nil
		}
		return ports.SSMRunResult{Status: "Success",
			Stdout: `{"revision":"` + r.resolvedRevision + `","locked":{"rev":"` + r.resolvedRevision + `"}}`}, nil
	case "recorded-deploy", "readback-rex":
		target := argv[len(argv)-1]
		if strings.HasSuffix(target, "/bin/rex") {
			return ports.SSMRunResult{Status: "Success", Stdout: r.rexPath + "\n"}, nil
		}
		if r.recordedRevision == "" || !strings.HasSuffix(target, "/"+r.recordedRevision) {
			return ports.SSMRunResult{Status: "Failed", ExitCode: 1, Stderr: "readlink: no such file or directory"}, nil
		}
		return ports.SSMRunResult{Status: "Success", Stdout: r.recordedRexPath + "\n"}, nil
	case "activate":
		r.mu.Lock()
		r.switchCalls++
		r.mu.Unlock()
		if r.activateExit != 0 {
			return ports.SSMRunResult{Status: "Failed", ExitCode: r.activateExit}, nil
		}
		return ports.SSMRunResult{Status: "Success"}, nil
	case "rex-path":
		return ports.SSMRunResult{Status: "Success", Stdout: r.rexPath + "\n"}, nil
	case "record-deploy":
		return ports.SSMRunResult{Status: "Success"}, nil
	case "operator-grant":
		return ports.SSMRunResult{Status: "Success"}, nil
	case "serve-daemon-reload", "serve-enable", "serve-restart":
		return ports.SSMRunResult{Status: "Success"}, nil
	case "serve-poll":
		return ports.SSMRunResult{Status: "Success", Stdout: r.nextServeState() + "\n"}, nil
	case "serve-status":
		return ports.SSMRunResult{Status: "Success", Stdout: r.serveStatus}, nil
	case "readback-records":
		if r.recordedRevision == "" {
			return ports.SSMRunResult{Status: "Failed", ExitCode: 2, Stderr: "ls: cannot access"}, nil
		}
		return ports.SSMRunResult{Status: "Success", Stdout: r.recordedRevision + "\n"}, nil
	case "readback-unit":
		result := ports.SSMRunResult{Status: "Success", Stdout: r.unitState + "\n"}
		if r.unitState != "active" {
			result.Status, result.ExitCode = "Failed", 3
		}
		return result, nil
	case "readback-serve":
		return ports.SSMRunResult{Status: "Success", Stdout: r.serveStatus}, nil
	case "readback-links":
		if r.linkExit != 0 {
			return ports.SSMRunResult{Status: "Failed", ExitCode: r.linkExit, Stderr: "ls: cannot access '" + r.missingLink + "': No such file or directory"}, nil
		}
		var out strings.Builder
		for _, link := range configLinks() {
			if link == r.missingLink {
				continue
			}
			out.WriteString("lrwxrwxrwx 1 " + account + " " + account + " 64 Nov 26 12:00 " + link + " -> /nix/store/x\n")
		}
		return ports.SSMRunResult{Status: "Success", Stdout: out.String()}, nil
	case "readback-linger":
		return ports.SSMRunResult{Status: "Success", Stdout: r.linger + "\n"}, nil
	default:
		return ports.SSMRunResult{Status: "Success"}, nil
	}
}

func (r *profileRunner) timeoutFor(t *testing.T, step string) time.Duration {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	budget, ok := r.budgets[step]
	if !ok {
		t.Fatalf("step %q ran with no deadline", step)
	}
	return budget.Round(time.Minute)
}

func (r *profileRunner) nextServeState() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.serveStates) == 0 {
		return "inactive"
	}
	state := r.serveStates[0]
	if len(r.serveStates) > 1 {
		r.serveStates = r.serveStates[1:]
	}
	return state
}

func (r *profileRunner) steps() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.requests))
	for _, req := range r.requests {
		out = append(out, stepOf(req.Comment))
	}
	return out
}

func (r *profileRunner) programs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.requests))
	for _, req := range r.requests {
		out = append(out, req.Command)
	}
	return out
}

func (r *profileRunner) programFor(t *testing.T, step string, nth int) string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := 0
	for _, req := range r.requests {
		if stepOf(req.Comment) != step {
			continue
		}
		if seen == nth {
			return req.Command
		}
		seen++
	}
	t.Fatalf("no request for step %q at index %d (steps: %v)", step, nth, stepOfAll(r.requests))
	return ""
}

func (r *profileRunner) countStep(step string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, req := range r.requests {
		if stepOf(req.Comment) == step {
			count++
		}
	}
	return count
}

func stepOfAll(requests []ports.SSMRunRequest) []string {
	out := make([]string, 0, len(requests))
	for _, req := range requests {
		out = append(out, stepOf(req.Comment))
	}
	return out
}

func stepOf(comment string) string {
	if index := strings.LastIndex(comment, ":"); index >= 0 {
		return comment[index+1:]
	}
	return comment
}

func argvOf(program string) []string {
	index := strings.Index(program, "exec ")
	if index < 0 {
		return nil
	}
	line := strings.TrimSuffix(program[index+len("exec "):], "\n")
	var argv []string
	for {
		open := strings.Index(line, "'")
		if open < 0 {
			return argv
		}
		rest := line[open+1:]
		close := strings.Index(rest, "'")
		if close < 0 {
			return argv
		}
		argv = append(argv, rest[:close])
		line = rest[close+1:]
	}
}

const shellMetacharacters = " \t\r\n;|&$`'\"\\<>()*!~{}[]"

func assertArgvOnly(t *testing.T, runner *profileRunner) {
	t.Helper()
	for _, program := range runner.programs() {
		argv := argvOf(program)
		if len(argv) == 0 {
			t.Fatalf("a program carried no argument array: %q", program)
		}
		for _, arg := range argv {
			if strings.ContainsAny(arg, shellMetacharacters) {
				t.Fatalf("argument %q carries shell syntax in program %q", arg, program)
			}
		}
		stripped := program
		for _, arg := range argv {
			stripped = strings.Replace(stripped, "'"+arg+"'", "", 1)
		}
		for _, banned := range []string{";", "|", "$", "`", ">", "<", "&&"} {
			if strings.Contains(stripped, banned) {
				t.Fatalf("program %q carries %q outside its arguments", program, banned)
			}
		}
	}
}
