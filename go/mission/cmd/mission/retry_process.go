package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"mission.local/prototype/internal/domain/mission"
)

const retryExecEnv = "MISSION_INTERNAL_RETRY_EXEC"

func retryExec(args []string) int {
	gate := os.NewFile(3, "launch permission")
	status := os.NewFile(4, "exec status")
	defer status.Close()
	var ready [1]byte
	_, e := io.ReadFull(gate, ready[:])
	_ = gate.Close()
	if e == nil {
		syscall.CloseOnExec(4)
		_ = os.Unsetenv(retryExecEnv)
		e = syscall.Exec(args[0], args[1:], os.Environ())
	}
	fmt.Fprint(status, e)
	return 1
}

func (s *App) startRetryProcess(h, id, name string, cmd *exec.Cmd) error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	read, permit, e := os.Pipe()
	if e != nil {
		return e
	}
	defer read.Close()
	defer permit.Close()
	status, report, e := os.Pipe()
	if e != nil {
		return e
	}
	defer status.Close()
	defer report.Close()
	cmd.Args = append([]string{exe, cmd.Path}, cmd.Args...)
	cmd.Path, cmd.ExtraFiles = exe, []*os.File{read, report}
	cmd.Env = append(cmd.Env, retryExecEnv+"=1")
	_, e = s.update(h, func(r *mission.Record) error {
		a, e := runFor(r, id)
		if e != nil {
			return e
		}
		if a.Sortie != r.State.Sortie || a.Machine != s.Catalog.Machine() || a.Status != "running" || pendingRetry(*a) {
			return mission.Problem("claim_lost", "run %s no longer holds its launch", id)
		}
		for i := len(a.Events) - 1; i >= 0; i-- {
			if a.Events[i].Type == "run-resumed" {
				break
			}
			if a.Events[i].Type == "process-start" {
				return mission.Problem("claim_held", "run %s already started", id)
			}
		}
		if !retryProcessStopped(*a) {
			return mission.Problem("claim_held", "run %s already has a process reserved", id)
		}
		if e := cmd.Start(); e != nil {
			return e
		}
		a.PID, a.ProcessExited = cmd.Process.Pid, false
		return nil
	})
	_ = report.Close()
	_ = read.Close()
	if e == nil {
		_, e = s.update(h, func(r *mission.Record) error {
			a, e := runFor(r, id)
			if e != nil {
				return e
			}
			if a.Sortie != r.State.Sortie || a.Status != "running" || a.PID != cmd.Process.Pid || pendingRetry(*a) {
				return mission.Problem("claim_lost", "run %s no longer holds its launch", id)
			}
			if _, e := permit.Write([]byte{1}); e != nil {
				return e
			}
			_ = permit.Close()
			b, e := io.ReadAll(status)
			if e != nil {
				return e
			}
			if len(b) != 0 {
				return fmt.Errorf("%s", strings.TrimSpace(string(b)))
			}
			trackStart(a, cmd.Process.Pid, name)
			return nil
		})
	}
	_ = permit.Close()
	if e != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	return e
}
