package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

var beatInterval = 30 * time.Second

func runAgent(s *App, handle, agent, cwd string, argv []string) (mission.Record, error) {
	if len(argv) == 0 {
		return mission.Record{}, mission.Problem("usage", "run requires -- COMMAND ARGS...")
	}
	c, e := s.claim(handle, "", runSpec{Actor: agent, Cwd: cwd})
	if e != nil {
		return mission.Record{}, e
	}
	id := c.Attempt.ID
	output := s.Repo.Artifacts(c)
	if e = os.MkdirAll(filepath.Dir(output), 0700); e != nil {
		return s.release(handle, "", id, "launch setup failed: "+e.Error())
	}
	log, e := os.OpenFile(filepath.Join(filepath.Dir(output), "session.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		r, _ := s.release(handle, "", id, "launch setup failed: "+e.Error())
		return r, e
	}
	defer log.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = c.Attempt.Cwd
	cmd.Env = os.Environ()
	for k, v := range c.Environment {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = io.MultiWriter(os.Stderr, log)
	cmd.Stderr = io.MultiWriter(os.Stderr, log)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 3 * time.Second
	if e = cmd.Start(); e != nil {
		r, fe := s.release(handle, "", id, "process did not start: "+e.Error())
		if fe != nil {
			return r, fe
		}
		return r, mission.Problem("process_start_failed", "%v", e)
	}
	pid := cmd.Process.Pid
	_, e = s.update(handle, func(r *mission.Record) error {
		a, e := runFor(r, id)
		if e != nil {
			return e
		}
		a.PID = pid
		a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "process-start", At: mission.Now(), Summary: fmt.Sprintf("Tracked process %d started", pid)})
		return nil
	})
	if e == nil {
		e = s.Beats.Beat(id, time.Now())
	}
	lost := make(chan error, 1)
	if e != nil {
		lost <- e
		_ = syscall.Kill(-pid, syscall.SIGTERM)
	}
	sigs := make(chan os.Signal, 2)
	done := make(chan struct{})
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		tick := time.NewTicker(beatInterval)
		defer tick.Stop()
		stop := func() {
			_ = syscall.Kill(-pid, syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
		}
		for {
			select {
			case <-sigs:
				stop()
				return
			case <-tick.C:
				if e := s.beat(handle, id); e != nil {
					if d, ok := e.(*mission.DomainError); ok && d.Code == "claim_lost" {
						lost <- e
						stop()
						return
					}
				}
			case <-done:
				return
			}
		}
	}()
	waitErr := cmd.Wait()
	close(done)
	signal.Stop(sigs)
	_ = log.Sync()
	code := 0
	if waitErr != nil {
		code = 1
		if x, ok := waitErr.(*exec.ExitError); ok {
			code = x.ExitCode()
		}
	}
	r, e := s.update(handle, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		a.ProcessExited, a.ExitCode = true, code
		a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "process-exit", At: mission.Now(), Summary: fmt.Sprintf("Wait observed exit %d", code)})
		return nil
	})
	if e != nil {
		return r, e
	}
	select {
	case e := <-lost:
		return r, e
	default:
	}
	if syscall.Kill(-pid, 0) == nil {
		return r, mission.Problem("needs_reconciliation", "tracked process exited, but descendants remain in process group %d; the claim is kept", pid)
	}
	if _, e := runFor(&r, id); e != nil {
		return r, nil
	}
	if waitErr == nil {
		if done, e := s.finish(handle, id, false, "Run wrapper observed process exit"); e == nil {
			return done, nil
		} else if rel, re := s.release(handle, "", id, "process exited without completing: "+e.Error()); re == nil {
			return rel, e
		}
	}
	rel, e := s.release(handle, "", id, fmt.Sprintf("process exited with code %d without completing", code))
	if e != nil {
		return rel, e
	}
	return rel, mission.Problem("process_failed", "agent process exited with code %d; the claim is released", code)
}
