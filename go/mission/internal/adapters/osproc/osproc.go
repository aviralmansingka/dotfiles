package osproc

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/ports/proc"
)

type Starter struct{}

type process struct {
	cmd   *exec.Cmd
	group bool
}

func (Starter) LookPath(file string) (string, error) { return exec.LookPath(file) }

func (Starter) Start(ctx context.Context, s proc.Spec) (proc.Process, error) {
	cmd := exec.CommandContext(ctx, s.Argv[0], s.Argv[1:]...)
	if s.Path != "" {
		cmd.Path, cmd.Err = s.Path, nil
	}
	cmd.Dir, cmd.Env = s.Dir, s.Env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s.Stdin, s.Stdout, s.Stderr
	if s.OwnGroup || s.OwnSession {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: s.OwnGroup, Setsid: s.OwnSession}
	}
	cmd.WaitDelay = s.WaitDelay
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &process{cmd: cmd, group: s.OwnGroup}, nil
}

func (p *process) Pid() int { return p.cmd.Process.Pid }

func (p *process) Wait() error { return p.cmd.Wait() }

func (p *process) Signal(sig syscall.Signal) error {
	if p.group {
		return syscall.Kill(-p.cmd.Process.Pid, sig)
	}
	return p.cmd.Process.Signal(sig)
}

func UnitEnabled(unit string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, e := exec.CommandContext(ctx, "systemctl", "--user", "is-enabled", unit).Output()
	return e == nil && strings.TrimSpace(string(out)) == "enabled"
}

func BootedAt() time.Time {
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}
	}
	_, rest, _ := strings.Cut(string(stat), "\nbtime ")
	line, _, _ := strings.Cut(rest, "\n")
	seconds, err := strconv.ParseInt(line, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(seconds, 0)
}
