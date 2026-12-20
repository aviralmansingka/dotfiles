package checks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type Runner struct{}

func New() *Runner { return &Runner{} }

func (r *Runner) Fingerprint(a mission.Attempt, st mission.Step, snap mission.Snapshot) (mission.Snapshot, error) {
	value := snap.ArtifactHash
	if snap.ArtifactErr != nil {
		value = "unavailable:" + snap.ArtifactErr.Error()
	}
	values := []string{a.ID, mission.DefinitionHash(st), value}
	goTestDeclared, cmdDeclared := false, false
	for _, name := range mission.StepChecks(st) {
		if name == mission.CheckGoTest {
			goTestDeclared = true
		}
		if strings.HasPrefix(name, mission.CmdCheckPrefix) {
			cmdDeclared = true
		}
	}
	if goTestDeclared || cmdDeclared {
		h, e := repositoryHash(a.Cwd)
		if goTestDeclared {
			snap.RepoErr = e
		}
		if e != nil {
			h = "unavailable:" + e.Error()
		}
		values = append(values, h)
	}
	snap.Hash = mission.Digest([]byte(strings.Join(values, "\n")))
	return snap, nil
}

func (r *Runner) Run(name, cwd string, snap mission.Snapshot) (mission.CheckResult, []byte, error) {
	res := mission.CheckResult{Check: name, Version: "1"}
	switch {
	case name == mission.CheckGoTest:
		verdict, summary, log := goTestCheck(cwd, snap)
		res.Verdict, res.Summary = verdict, summary
		return res, log, nil
	case strings.HasPrefix(name, mission.CmdCheckPrefix):
		verdict, summary, log := cmdCheck(name, cwd)
		res.Verdict, res.Summary = verdict, summary
		return res, log, nil
	}
	return res, nil, fmt.Errorf("unknown check %q", name)
}

func moduleRoot(cwd string) (string, error) {
	var found []string
	e := filepath.WalkDir(cwd, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor":
				return fs.SkipDir
			}
			return nil
		}
		if d.Name() == "go.mod" {
			found = append(found, filepath.Dir(p))
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("go-test requires a go.mod inside the checkout")
	case 1:
		return found[0], nil
	}
	sort.Strings(found)
	return "", fmt.Errorf("go-test found %d Go modules in the checkout; keep one", len(found))
}

func repositoryHash(cwd string) (string, error) {
	top, e := exec.Command("git", "-C", cwd, "rev-parse", "--show-toplevel").Output()
	if e != nil {
		return "", fmt.Errorf("go-test evidence requires a Git checkout")
	}
	root, e := filepath.EvalSymlinks(strings.TrimSpace(string(top)))
	if e != nil || root != cwd {
		return "", fmt.Errorf("go-test requires the Git checkout root as the attempt cwd")
	}
	module, e := moduleRoot(cwd)
	if e != nil {
		return "", e
	}
	rel, e := filepath.Rel(cwd, module)
	if e != nil {
		return "", e
	}
	args := []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"}
	if rel != "." {
		args = append(args, "--", filepath.ToSlash(rel))
	}
	c := exec.Command("git", append([]string{"-C", cwd}, args...)...)
	b, e := c.Output()
	if e != nil {
		return "", fmt.Errorf("go-test evidence requires a Git checkout")
	}
	files := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
	sort.Strings(files)
	if len(files) > 10000 {
		return "", fmt.Errorf("source snapshot exceeds 10000 files")
	}
	var tree bytes.Buffer
	var total int64
	for _, name := range files {
		if name == "" {
			continue
		}
		p := filepath.Join(cwd, filepath.FromSlash(name))
		inside, e := filepath.Rel(module, p)
		if e != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(os.PathSeparator)) {
			return "", fmt.Errorf("source path escapes the Go module")
		}
		name = filepath.ToSlash(inside)
		st, e := os.Lstat(p)
		if os.IsNotExist(e) {
			fmt.Fprintf(&tree, "%s\x00deleted\n", name)
			continue
		}
		if e != nil {
			return "", e
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("source snapshot contains symlink %s; cannot establish a complete input fingerprint", name)
		}
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("cannot snapshot %s", name)
		}
		total += st.Size()
		if total > 64<<20 {
			return "", fmt.Errorf("source snapshot exceeds 64 MiB")
		}
		b, e := boundedFile(p, 16<<20)
		if e != nil {
			return "", e
		}
		fmt.Fprintf(&tree, "%s\x00%s\x00%s\n", name, st.Mode(), mission.Digest(b))
	}
	return mission.Digest(tree.Bytes()), nil
}

type cappedOutput struct {
	buf       bytes.Buffer
	truncated bool
}

func (b *cappedOutput) Bytes() []byte { return b.buf.Bytes() }

func (b *cappedOutput) Write(p []byte) (int, error) {
	const limit = 1 << 20
	n := len(p)
	if drop := b.buf.Len() + n - limit; drop > 0 {
		b.truncated = true
		p = p[max(0, drop-b.buf.Len()):]
		b.buf.Next(drop)
	}
	_, _ = b.buf.Write(p)
	return n, nil
}

type checkRun struct {
	exit      int
	exited    bool
	err       error
	deadline  bool
	leftover  bool
	truncated bool
	log       []byte
}

func runGrouped(cwd string, env []string, command ...string) checkRun {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, command[0], command[1:]...)
	c.Dir = cwd
	if env == nil {
		env = os.Environ()
	}
	c.Env = env
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.WaitDelay = 3 * time.Second
	c.Cancel = func() error {
		if c.Process == nil {
			return nil
		}
		return syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
	var log cappedOutput
	c.Stdout = &log
	c.Stderr = &log
	e := c.Run()
	if errors.Is(e, exec.ErrWaitDelay) {
		e = nil
	}
	v := checkRun{exit: -1, err: e, deadline: ctx.Err() != nil, truncated: log.truncated}
	if c.Process != nil && syscall.Kill(-c.Process.Pid, 0) == nil {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		v.leftover = true
		log.Write([]byte("\n[mission] the check left processes running in its group; they were stopped and the verdict comes from its exit status\n"))
	}
	v.log = log.Bytes()
	var exit *exec.ExitError
	if errors.As(e, &exit) {
		v.exited, v.exit = true, exit.ExitCode()
	}
	return v
}

func (v checkRun) passedSummary(summary string) string {
	if v.leftover {
		summary += "; stopped processes it left running"
	}
	if v.truncated {
		summary += "; log truncated at 1 MiB"
	}
	return summary
}

func goTestCheck(cwd string, snap mission.Snapshot) (mission.Verdict, string, []byte) {
	module, e := moduleRoot(cwd)
	if snap.RepoErr != nil {
		return mission.VerdictInconclusive, snap.RepoErr.Error(), nil
	}
	if e != nil {
		return mission.VerdictInconclusive, e.Error(), nil
	}
	v := runGrouped(module, append(os.Environ(), "GOTOOLCHAIN=local"), "go", "test", "./...")
	if v.deadline {
		return mission.VerdictInconclusive, "Go tests exceeded the two-minute deadline", v.log
	}
	if v.exited {
		return mission.VerdictFailed, fmt.Sprintf("go test ./... exited %d", v.exit), v.log
	}
	if v.err != nil {
		return mission.VerdictInconclusive, "Could not run Go tests: " + v.err.Error(), v.log
	}
	return mission.VerdictPassed, v.passedSummary("go test ./... passed"), v.log
}

func cmdCheck(name, cwd string) (mission.Verdict, string, []byte) {
	body := strings.TrimSpace(strings.TrimPrefix(name, mission.CmdCheckPrefix))
	v := runGrouped(cwd, nil, "sh", "-c", body)
	if v.deadline {
		return mission.VerdictInconclusive, name + " exceeded the two-minute deadline", v.log
	}
	if v.exited && v.exit == 127 {
		return mission.VerdictInconclusive, fmt.Sprintf("%s: required tool %s not found (exit 127)", name, missingTool(v.log)), v.log
	}
	if v.exited {
		return mission.VerdictFailed, fmt.Sprintf("%s exited %d", name, v.exit), v.log
	}
	if v.err != nil {
		return mission.VerdictInconclusive, "Could not run " + name + ": " + v.err.Error(), v.log
	}
	return mission.VerdictPassed, v.passedSummary(name + " passed"), v.log
}

var notFoundRE = regexp.MustCompile(`([^\s:]+): (?:command )?not found`)

func missingTool(log []byte) string {
	m := notFoundRE.FindAllSubmatch(log, -1)
	if len(m) == 0 {
		return "unknown"
	}
	return string(m[len(m)-1][1])
}
