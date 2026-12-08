package main

import (
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

var beatInterval = 30 * time.Second

func runAgent(s *App, handle, agent, cwd string, argv []string) (mission.Record, error) {
	if len(argv) == 0 {
		return mission.Record{}, mission.Problem("usage", "run requires --harness NAME or -- COMMAND ARGS...")
	}
	h, step := handle, ""
	if strings.Count(handle, "/") == 2 {
		i := strings.LastIndex(handle, "/")
		h, step = handle[:i], handle[i+1:]
	}
	c, e := s.claim(h, step, runSpec{Actor: agent, Harness: harnessOf(argv), Cwd: cwd, Seat: seatFromEnv()})
	if e != nil {
		return mission.Record{}, e
	}
	return s.runProcess(c, argv, platform.Terminal(), true)
}

type harnessRun struct {
	Step, Harness, Agent, Cwd string
	Headless, Fresh, Take     bool
	Here                      bool
	Extra                     []string
}

func (s *App) runHarness(h string, req harnessRun) (any, error) {
	hs, e := harnessNamed(req.Harness)
	if e != nil {
		return nil, e
	}
	if !req.Headless && !req.Here && seatFromEnv() != nil {
		return s.openRunWindow(h, req)
	}
	var c mission.Claim
	if id := os.Getenv("MISSION_RUN"); req.Here && id != "" {
		c, e = s.adoptRun(h, id)
	} else {
		c, e = s.prepareRun(h, hs, req)
	}
	if e != nil {
		return nil, e
	}
	argv, e := s.harnessArgv(c, hs, req.Headless)
	if e == nil && len(req.Extra) > 0 {
		argv = append(append([]string{argv[0]}, req.Extra...), argv[1:]...)
	}
	if e != nil {
		r, _ := s.release(c.Handle, "", c.Attempt.ID, "harness did not start: "+e.Error())
		return r, e
	}
	return s.runProcess(c, argv, !req.Headless && platform.Terminal(), false)
}

func (s *App) prepareRun(h string, hs harness, req harnessRun) (mission.Claim, error) {
	c, e := s.claim(h, req.Step, runSpec{Actor: platform.Fallback(req.Agent, hs.Name), Harness: hs.Name, Cwd: req.Cwd, Seat: seatFromEnv(), Take: req.Take})
	if e != nil {
		return c, e
	}
	var out mission.Claim
	_, e = s.update(c.Handle, func(r *mission.Record) error {
		a, e := runFor(r, c.Attempt.ID)
		if e != nil {
			return e
		}
		prev := previousRun(*r, *a)
		switch {
		case !req.Fresh && prev != nil && prev.Harness == hs.Name && prev.SessionID != "" && hs.canResume() && sessionWritten(*prev):
			a.SessionID, a.SessionFile = prev.SessionID, prev.SessionFile
		case hs.PresetSession != "":
			a.SessionID = hs.presetSession(a.Cwd)
			a.SessionFile = hs.transcript(a.Cwd, a.SessionID)
		}
		out, e = s.emitClaim(*r, *a)
		return e
	})
	return out, e
}

// sessionWritten is whether a run's harness ever wrote the session it was given.
// A harness writes its session file only after its first reply, so a run stopped
// before then has nothing to resume, and the next run starts fresh with the full
// brief. A run without a known file is taken at its word.
func sessionWritten(a mission.Attempt) bool {
	if a.SessionFile == "" {
		return true
	}
	_, e := os.Stat(a.SessionFile)
	return e == nil
}

func (s *App) adoptRun(h, id string) (mission.Claim, error) {
	var out mission.Claim
	_, e := s.update(h, func(r *mission.Record) error {
		a, e := runFor(r, id)
		if e != nil {
			return e
		}
		if seat := seatFromEnv(); seat != nil {
			if a.Seat != nil {
				seat.Window = a.Seat.Window
				seat.Session = platform.Fallback(seat.Session, a.Seat.Session)
			}
			a.Seat = seat
		}
		out, e = s.emitClaim(*r, *a)
		return e
	})
	return out, e
}

func previousRun(r mission.Record, current mission.Attempt) *mission.Attempt {
	for i := len(r.State.Attempts) - 1; i >= 0; i-- {
		a := r.State.Attempts[i]
		if a.ID != current.ID && a.Step == current.Step && a.Sequence < current.Sequence {
			return &a
		}
	}
	return nil
}

func (s *App) harnessArgv(c mission.Claim, hs harness, headless bool) ([]string, error) {
	r, e := s.load(c.Handle)
	if e != nil {
		return nil, e
	}
	a, e := mission.FindAttempt(&r.State, c.Attempt.ID)
	if e != nil {
		return nil, e
	}
	brief := c.Environment["MISSION_BRIEF"]
	text, e := os.ReadFile(brief)
	if e != nil {
		return nil, e
	}
	vars := map[string]string{"brief_text": string(text), "brief_file": brief, "session": a.SessionID}
	template := hs.Interactive
	if headless {
		template = hs.Headless
	}
	if prev := previousRun(r, *a); prev != nil && a.SessionID != "" && a.SessionID == prev.SessionID {
		vars["message"] = s.resumeMessage(r, *a, *prev)
		template = hs.Resume
		if headless {
			template = hs.ResumeHeadless
		}
	}
	return expand(template, vars), nil
}

func (s *App) openRunWindow(h string, req harnessRun) (any, error) {
	hs, _ := harnessNamed(req.Harness)
	c, e := s.prepareRun(h, hs, req)
	if e != nil {
		return nil, e
	}
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	seat := seatFromEnv()
	session, e := rexSessionOf(seat)
	if e != nil {
		s.release(c.Handle, "", c.Attempt.ID, "rex window did not open: "+e.Error())
		return nil, e
	}
	line := strings.Join([]string{"exec", "env", shellQuote("MISSION_RUN=" + c.Attempt.ID), shellQuote(exe), "run", shellQuote(c.Handle), shellQuote(c.Step.ID), "--harness", shellQuote(hs.Name), "--here"}, " ")
	if len(req.Extra) > 0 {
		line += " --"
		for _, x := range req.Extra {
			line += " " + shellQuote(x)
		}
	}
	label := fmt.Sprintf("%s %s %s", strings.SplitN(c.Handle, "/", 2)[1], c.Step.ID, c.Attempt.Agent)
	v, e := rexAPI("session.new_window", map[string]any{
		"session_id":   session,
		"window_label": label,
		"layout": map[string]any{"block": map[string]any{"flavor": terminalFlavor, "label": label,
			"options": map[string]any{"command": []any{loginShell(), "-l", "-c", line}, "cwd": c.Attempt.Cwd, "shell": filepath.Base(loginShell())}}},
	})
	if e != nil {
		r, _ := s.release(c.Handle, "", c.Attempt.ID, "rex window did not open: "+e.Error())
		_ = r
		return nil, rexProblem("session.new_window", e)
	}
	_, e = s.update(c.Handle, func(r *mission.Record) error {
		a, e := runFor(r, c.Attempt.ID)
		if e != nil {
			return e
		}
		a.Seat = &mission.Seat{Mux: "rex", Session: platform.Fallback(seat.Session, session), Window: text(v["window_id"]), Block: seatedBlock(v)}
		c.Attempt = *a
		return nil
	})
	return c, e
}

func newUUID() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (s *App) runProcess(c mission.Claim, argv []string, interactive, completeOnExit bool) (mission.Record, error) {
	handle, id := c.Handle, c.Attempt.ID
	output := s.Repo.Artifacts(c)
	if e := os.MkdirAll(filepath.Dir(output), 0700); e != nil {
		return s.release(handle, "", id, "launch setup failed: "+e.Error())
	}
	log, e := os.OpenFile(filepath.Join(filepath.Dir(output), "session.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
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
	if !interactive && harnessOf(argv) != "" {
		cmd.Stdin = nil
	}
	if interactive {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	} else {
		cmd.Stdout = io.MultiWriter(os.Stderr, log)
		cmd.Stderr = io.MultiWriter(os.Stderr, log)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	cmd.WaitDelay = 3 * time.Second
	if e = cmd.Start(); e != nil {
		r, fe := s.release(handle, "", id, "process did not start: "+e.Error())
		if fe != nil {
			return r, fe
		}
		return r, mission.Problem("process_start_failed", "%v", e)
	}
	pid := cmd.Process.Pid
	target := -pid
	if interactive {
		target = pid
	}
	_, e = s.update(handle, func(r *mission.Record) error {
		a, e := runFor(r, id)
		if e != nil {
			return e
		}
		a.PID = pid
		a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "process-start", At: mission.Now(), Summary: fmt.Sprintf("Tracked process %d started: %s", pid, filepath.Base(argv[0]))})
		return nil
	})
	if e == nil {
		e = s.Beats.Beat(id, time.Now())
	}
	lost := make(chan error, 1)
	if e != nil {
		lost <- e
		_ = syscall.Kill(target, syscall.SIGTERM)
	}
	sigs := make(chan os.Signal, 2)
	done := make(chan struct{})
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		tick := time.NewTicker(beatInterval)
		defer tick.Stop()
		stop := func() {
			_ = syscall.Kill(target, syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = syscall.Kill(target, syscall.SIGKILL)
			}
		}
		for {
			select {
			case <-sigs:
				if !interactive {
					stop()
					return
				}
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
	if !interactive && syscall.Kill(target, 0) == nil {
		return r, mission.Problem("needs_reconciliation", "tracked process exited, but descendants remain in process group %d; the claim is kept", pid)
	}
	if _, e := runFor(&r, id); e != nil {
		return r, nil
	}
	if completeOnExit && waitErr == nil {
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
	if waitErr != nil {
		return rel, mission.Problem("process_failed", "agent process exited with code %d; the claim is released", code)
	}
	return rel, nil
}
