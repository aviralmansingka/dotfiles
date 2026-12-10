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
	Model                     string
	Headless, Fresh, Take     bool
	Here, Resume              bool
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
	argv, e := s.harnessArgv(c, hs, req.Headless, req.Resume)
	argv = hs.withModel(argv, req.Model)
	if e == nil && len(req.Extra) > 0 {
		argv = append(append([]string{argv[0]}, req.Extra...), argv[1:]...)
	}
	if e != nil {
		if c.Attempt.RetryNote != "" {
			return nil, e
		}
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
		configureRun(*r, a, hs, req.Fresh)
		out, e = s.emitClaim(*r, *a)
		return e
	})
	return out, e
}

func configureRun(r mission.Record, a *mission.Attempt, hs harness, fresh bool) {
	prev := previousRun(r, *a)
	switch {
	case !fresh && prev != nil && prev.Sortie == a.Sortie && prev.Harness == hs.Name && prev.SessionID != "" && hs.canResume() && sessionWritten(*prev):
		a.SessionID, a.SessionFile = prev.SessionID, prev.SessionFile
	case hs.PresetSession != "":
		a.SessionID = hs.presetSession(a.Cwd)
		a.SessionFile = hs.transcript(a.Cwd, a.SessionID)
	}
}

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
				if seat.Block == a.Seat.Block {
					seat.Layer = a.Seat.Layer
				}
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

func (s *App) harnessArgv(c mission.Claim, hs harness, headless, resume bool) ([]string, error) {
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
	if resume && a.SessionID != "" && hs.canResume() {
		vars["message"] = s.stoppedRunMessage(r, *a)
		template = hs.Resume
		if headless {
			template = hs.ResumeHeadless
		}
	} else if prev := previousRun(r, *a); prev != nil && a.SessionID != "" && a.SessionID == prev.SessionID {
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
	return s.launchFloat(c, req, seatFromEnv(), false)
}

func (s *App) launchFloat(c mission.Claim, req harnessRun, anchor *mission.Seat, keepClaim bool) (mission.Claim, error) {
	seat, e := s.floatRun(c.Handle, c.Attempt, req, anchor)
	if e != nil {
		if !keepClaim {
			s.release(c.Handle, "", c.Attempt.ID, "rex float did not open: "+e.Error())
		}
		return c, e
	}
	_, e = s.update(c.Handle, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, c.Attempt.ID)
		if e != nil {
			return e
		}
		a.Seat = &seat
		c.Attempt = *a
		return nil
	})
	return c, e
}

const (
	floatBase  = 0.1
	floatStep  = 0.03
	floatSteps = 6
	floatSize  = 0.7
)

func (s *App) floatRun(h string, a mission.Attempt, req harnessRun, anchor *mission.Seat) (mission.Seat, error) {
	exe, e := os.Executable()
	if e != nil {
		return mission.Seat{}, e
	}
	session, e := rexSessionOf(anchor)
	if e != nil {
		return mission.Seat{}, e
	}
	view, e := rexAPI("session.view", map[string]any{"session_id": session})
	if e != nil {
		return mission.Seat{}, rexProblem("session.view", e)
	}
	window, floating := windowHolding(view, anchor.Block)
	if window = platform.Fallback(window, anchor.Window); window == "" {
		return mission.Seat{}, mission.Problem("rex_error", "no rex window holds block %q", anchor.Block)
	}
	offset := floatBase + floatStep*float64(floating%floatSteps)
	label := fmt.Sprintf("%s %s %s", strings.SplitN(h, "/", 2)[1], a.Step, a.Agent)
	v, e := rexAPI("session.new_layer", map[string]any{
		"session_id": session,
		"window_id":  window,
		"bounds":     map[string]any{"x": offset, "y": offset, "w": floatSize, "h": floatSize},
		"focus":      false,
		"layout": map[string]any{"block": map[string]any{"flavor": terminalFlavor, "label": label,
			"options": map[string]any{"command": []any{loginShell(), "-l", "-c", s.runLine(exe, h, a, req)}, "cwd": a.Cwd, "shell": filepath.Base(loginShell())}}},
	})
	if e != nil {
		return mission.Seat{}, rexProblem("session.new_layer", e)
	}
	block, layer := seatedBlock(v), text(v["layer_id"])
	if block == "" {
		return mission.Seat{}, mission.Problem("rex_error", "rex created the float for %s without returning its block id", a.ID)
	}
	if layer != "" {
		if _, e := rexAPI("session.set_layer_state", map[string]any{"session_id": session, "layer_id": layer, "state": "minimized"}); e != nil {
			return mission.Seat{}, rexProblem("session.set_layer_state", e)
		}
	}
	return mission.Seat{Mux: "rex", Session: platform.Fallback(anchor.Session, session), Window: window, Block: block, Layer: layer}, nil
}

func windowHolding(view map[string]any, block string) (string, int) {
	windows, _ := view["windows"].([]any)
	for _, w := range windows {
		wm, _ := w.(map[string]any)
		layers, _ := wm["layers"].([]any)
		holds, floating := false, 0
		for _, l := range layers {
			lm, _ := l.(map[string]any)
			if text(lm["kind"]) == "floating" {
				floating++
			}
			blocks, _ := lm["blocks"].([]any)
			for _, b := range blocks {
				bm, _ := b.(map[string]any)
				holds = holds || text(bm["block_id"]) == block
			}
		}
		if holds {
			return text(wm["window_id"]), floating
		}
	}
	return "", 0
}

func (s *App) runLine(exe, h string, a mission.Attempt, req harnessRun) string {
	parts := []string{"exec", "env", shellQuote("MISSION_RUN=" + a.ID), shellQuote("MISSION_VAULT=" + s.Repo.VaultPath())}
	if actor := runActor(a); actor != "" {
		parts = append(parts, shellQuote("MISSION_ACTOR="+actor))
	}
	parts = append(parts, shellQuote(exe), "run", shellQuote(h), shellQuote(a.Step), "--harness", shellQuote(req.Harness), "--here")
	if req.Model != "" {
		parts = append(parts, "--model", shellQuote(req.Model))
	}
	if req.Resume {
		parts = append(parts, "--resume")
	}
	if len(req.Extra) > 0 {
		parts = append(parts, "--")
		for _, x := range req.Extra {
			parts = append(parts, shellQuote(x))
		}
	}
	return strings.Join(parts, " ")
}

func runActor(a mission.Attempt) string {
	if role, e := mission.RoleOf(a.Agent); e == nil && role != mission.RoleGeneral && role != mission.RoleCommander {
		return a.Agent
	}
	return os.Getenv("MISSION_ACTOR")
}

func newUUID() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func trackStart(a *mission.Attempt, pid int, name string) {
	a.PID, a.ProcessExited = pid, false
	a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "process-start", At: mission.Now(), Summary: fmt.Sprintf("Tracked process %d started: %s", pid, name)})
}

func (s *App) runProcess(c mission.Claim, argv []string, interactive, completeOnExit bool) (mission.Record, error) {
	handle, id := c.Handle, c.Attempt.ID
	retrying := c.Attempt.RetryNote != ""
	cannotStart := func(e error) (mission.Record, error) {
		if retrying {
			return mission.Record{}, e
		}
		r, fe := s.release(handle, "", id, "launch failed: "+e.Error())
		if fe != nil {
			return r, fe
		}
		return r, mission.Problem("process_start_failed", "%v", e)
	}
	output := s.Repo.Artifacts(c)
	if e := os.MkdirAll(filepath.Dir(output), 0700); e != nil {
		return cannotStart(e)
	}
	log, e := os.OpenFile(filepath.Join(filepath.Dir(output), "session.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return cannotStart(e)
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
	name := filepath.Base(argv[0])
	if retrying {
		if e := s.startRetryProcess(handle, id, name, cmd); e != nil {
			return cannotStart(e)
		}
	} else {
		if e := cmd.Start(); e != nil {
			return cannotStart(e)
		}
		_, e = s.update(handle, func(r *mission.Record) error {
			a, e := runFor(r, id)
			if e != nil {
				return e
			}
			trackStart(a, cmd.Process.Pid, name)
			return nil
		})
	}
	pid := cmd.Process.Pid
	target := -pid
	if interactive {
		target = pid
	}
	if e == nil {
		_ = s.Beats.Beat(id, time.Now())
	}
	lost := make(chan error, 1)
	halted := make(chan struct{})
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
				switch why, e := s.ownRun(handle, id, pid); why {
				case runHalted:
					close(halted)
					stop()
					return
				case runLost:
					lost <- e
					stop()
					return
				case runRetrying:
					stop()
					return
				default:
					_ = s.Beats.Beat(id, time.Now())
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
	stopped := false
	select {
	case <-halted:
		stopped = true
	default:
	}
	if a, _ := mission.FindAttempt(&r.State, id); stopped || a != nil && a.Status == mission.StatusStopped {
		return r, mission.Problem("run_stopped", "the general stopped %s; run %s keeps its claim and session for mission resume %s", handle, id, handle)
	}
	select {
	case e := <-lost:
		if a, _ := mission.FindAttempt(&r.State, id); a != nil && (a.Status == "failed" || a.Status == "succeeded") {
			return r, nil
		}
		return r, e
	default:
	}
	if !interactive && syscall.Kill(-pid, 0) == nil {
		return r, mission.Problem("needs_reconciliation", "tracked process exited, but descendants remain in process group %d; the claim is kept", pid)
	}
	if a, e := runFor(&r, id); e != nil || pendingRetry(*a) {
		return r, nil
	}
	if completeOnExit && waitErr == nil {
		brief, e := readBriefing(output, "complete")
		if e == nil {
			_, e = s.complete(handle, c.Attempt.Step, completeReq{Run: id, Briefing: brief, Note: "Run wrapper observed process exit"})
		}
		if e == nil {
			return s.load(handle)
		}
		if rel, re := s.release(handle, "", id, "process exited without completing: "+e.Error()); re == nil {
			return rel, e
		}
	}
	rel, e := s.releaseProcess(handle, id, fmt.Sprintf("process exited with code %d without completing", code))
	if e != nil {
		return rel, e
	}
	if waitErr != nil {
		return rel, mission.Problem("process_failed", "agent process exited with code %d; the claim is released", code)
	}
	return rel, nil
}

type runOwnership int

const (
	runHeld runOwnership = iota
	runHalted
	runLost
	runRetrying
)

func (s *App) ownRun(h, id string, pid int) (runOwnership, error) {
	r, e := s.load(h)
	if e != nil {
		return runHeld, e
	}
	a, e := mission.FindAttempt(&r.State, id)
	switch {
	case e != nil:
		return runLost, e
	case a.Status == mission.StatusStopped:
		return runHalted, nil
	}
	if _, e = runFor(&r, id); e != nil {
		return runLost, e
	}
	if a.PID != pid {
		return runLost, mission.Problem("claim_lost", "run %s now records process %d, not %d", id, a.PID, pid)
	}
	if pendingRetry(*a) {
		return runRetrying, nil
	}
	return runHeld, nil
}
