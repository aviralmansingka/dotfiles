package runs

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/app/verify"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/git"
	"mission.local/prototype/internal/ports/proc"
)

type Completer interface {
	Complete(h, stepID string, req verify.CompleteReq) (verify.Completion, error)
}

type Runs struct {
	Ledger    *ledger.Ledger
	Claims    *claims.Claims
	Reports   *claims.Reports
	Worktree  *claims.Worktree
	Completer Completer
	Seats     *seat.Seats
	Files     artifacts.Files
	Beats     bus.Heartbeats
	Host      git.Host
	Procs     proc.Starter
	Terminal  bool
	BeatEvery time.Duration
}

func runAgent(s *Runs, handle, agent, cwd string, argv []string) (mission.Record, error) {
	if len(argv) == 0 {
		return mission.Record{}, mission.Problem("usage", "run requires --harness NAME or -- COMMAND ARGS...")
	}
	h, step := handle, ""
	if strings.Count(handle, "/") == 2 {
		i := strings.LastIndex(handle, "/")
		h, step = handle[:i], handle[i+1:]
	}
	c, e := s.Claims.Claim(h, step, claims.RunSpec{Actor: agent, Harness: harness.Of(argv), Cwd: cwd, Seat: harness.SeatFromEnv()})
	if e != nil {
		return mission.Record{}, e
	}
	return s.runProcess(c, argv, s.Terminal, true)
}

func (s *Runs) Run(h string, in harness.Run) (any, error) {
	if in.Harness == "" && len(in.Extra) == 0 {
		return s.runFromLabels(h, in)
	}
	r, e := s.Ledger.Load(h)
	if e != nil {
		return nil, e
	}
	in.Agent = cmp.Or(in.Agent, labeledRun(r, in.Step).Agent)
	if in.Harness != "" {
		return s.runHarness(h, in)
	}
	if in.Step != "" {
		h += "/" + in.Step
	}
	return runAgent(s, h, in.Agent, in.Cwd, in.Extra)
}

func (s *Runs) runFromLabels(h string, in harness.Run) (any, error) {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return nil, e
	}
	step := in.Step
	if step == "" {
		next, e := mission.NextStep(r.Mission, r.State)
		if e != nil {
			return nil, e
		}
		step = next.ID
	}
	if _, e = r.Mission.StepIndex(step); e != nil {
		return nil, e
	}
	req := labeledRun(r, step)
	req.Model, req.Agent, req.Cwd = cmp.Or(in.Model, req.Model), cmp.Or(in.Agent, req.Agent), in.Cwd
	req.Headless, req.Fresh, req.Take = in.Headless || s.anchor(r) == nil && !s.Terminal, in.Fresh, in.Take
	return s.runHarness(h, req)
}

func (s *Runs) anchor(r mission.Record) *mission.Seat {
	if n := r.State.Sortie; n >= 1 && n <= len(r.State.Sorties) {
		if at := r.State.Sorties[n-1].Seat; at != nil && at.Mux == "rex" && s.Seats.Seated(at) {
			return at
		}
	}
	return harness.SeatFromEnv()
}

func labeledRun(r mission.Record, step string) harness.Run {
	return harness.Run{Step: step, Harness: harness.Label(r, step, "harness", "pi"), Model: harness.Label(r, step, "model", ""), Agent: fmt.Sprintf("trooper-%s-%d", r.Mission.Slug, len(r.State.Attempts)+1)}
}

func (s *Runs) runHarness(h string, req harness.Run) (any, error) {
	hs, e := harness.Named(req.Harness)
	if e != nil {
		return nil, e
	}
	if !req.Headless && !req.Here {
		r, e := s.Ledger.Load(h)
		if e != nil {
			return nil, e
		}
		if anchor := s.anchor(r); anchor != nil {
			return s.openRunWindow(h, req, anchor)
		}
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
	argv = hs.WithModel(argv, req.Model)
	if e == nil && len(req.Extra) > 0 {
		argv = append(append([]string{argv[0]}, req.Extra...), argv[1:]...)
	}
	if e != nil {
		r, _ := s.Claims.Release(c.Handle, "", c.Attempt.ID, "harness did not start: "+e.Error())
		return r, e
	}
	return s.runProcess(c, argv, !req.Headless && s.Terminal, false)
}

func (s *Runs) prepareRun(h string, hs harness.Harness, req harness.Run) (mission.Claim, error) {
	c, e := s.Claims.Claim(h, req.Step, claims.RunSpec{Actor: cmp.Or(req.Agent, hs.Name), Harness: hs.Name, Model: req.Model, Cwd: req.Cwd, Seat: harness.SeatFromEnv(), Take: req.Take})
	if e != nil {
		return c, e
	}
	var out mission.Claim
	_, e = s.Ledger.Update(c.Handle, func(r *mission.Record) error {
		a, e := r.State.HeldRun(c.Attempt.ID)
		if e != nil {
			return e
		}
		configureRun(*r, a, hs, req.Fresh)
		out, e = s.Claims.EmitClaim(*r, *a)
		return e
	})
	return out, e
}

func configureRun(r mission.Record, a *mission.Attempt, hs harness.Harness, fresh bool) {
	prev := previousRun(r, *a)
	switch {
	case !fresh && prev != nil && prev.Sortie == a.Sortie && prev.Harness == hs.Name && prev.SessionID != "" && hs.CanResume() && sessionWritten(*prev):
		a.UseSession(prev.SessionID, prev.SessionFile)
	case hs.PresetSession != "":
		id := hs.NewSession(a.Cwd)
		a.UseSession(id, hs.TranscriptFile(a.Cwd, id))
	}
}

func sessionWritten(a mission.Attempt) bool {
	if a.SessionFile == "" {
		return true
	}
	_, e := os.Stat(a.SessionFile)
	return e == nil
}

func (s *Runs) adoptRun(h, id string) (mission.Claim, error) {
	var out mission.Claim
	_, e := s.Ledger.Update(h, func(r *mission.Record) error {
		a, e := r.State.HeldRun(id)
		if e != nil {
			return e
		}
		if seat := harness.SeatFromEnv(); seat != nil {
			if a.Seat != nil {
				seat.Window = a.Seat.Window
				seat.Session = cmp.Or(seat.Session, a.Seat.Session)
				if seat.Block == a.Seat.Block {
					seat.Layer = a.Seat.Layer
				}
			}
			a.Seated(seat)
		}
		out, e = s.Claims.EmitClaim(*r, *a)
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

func (s *Runs) harnessArgv(c mission.Claim, hs harness.Harness, headless, resume bool) ([]string, error) {
	r, e := s.Ledger.Load(c.Handle)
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
	if resume && a.SessionID != "" && hs.CanResume() {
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
	return harness.Expand(template, vars), nil
}

func (s *Runs) openRunWindow(h string, req harness.Run, anchor *mission.Seat) (any, error) {
	hs, _ := harness.Named(req.Harness)
	c, e := s.prepareRun(h, hs, req)
	if e != nil {
		return nil, e
	}
	return s.launchFloat(c, req, anchor)
}

func (s *Runs) launchFloat(c mission.Claim, req harness.Run, anchor *mission.Seat) (mission.Claim, error) {
	seat, e := s.Seats.Float(c.Handle, c.Attempt, req, anchor)
	if e != nil {
		s.Claims.Release(c.Handle, "", c.Attempt.ID, "rex float did not open: "+e.Error())
		return c, e
	}
	_, e = s.Ledger.Update(c.Handle, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, c.Attempt.ID)
		if e != nil {
			return e
		}
		a.Seated(&seat)
		c.Attempt = *a
		return nil
	})
	return c, e
}

func (s *Runs) runProcess(c mission.Claim, argv []string, interactive, completeOnExit bool) (mission.Record, error) {
	handle, id := c.Handle, c.Attempt.ID
	output := s.Files.Artifacts(c)
	if e := os.MkdirAll(filepath.Dir(output), 0700); e != nil {
		return s.Claims.Release(handle, "", id, "launch setup failed: "+e.Error())
	}
	log, e := os.OpenFile(filepath.Join(filepath.Dir(output), "session.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		r, _ := s.Claims.Release(handle, "", id, "launch setup failed: "+e.Error())
		return r, e
	}
	defer log.Close()
	spec := proc.Spec{Argv: argv, Dir: c.Attempt.Cwd, Env: os.Environ(), WaitDelay: 3 * time.Second}
	for k, v := range c.Environment {
		spec.Env = append(spec.Env, k+"="+v)
	}
	spec.Stdin = os.Stdin
	if !interactive && harness.Of(argv) != "" {
		spec.Stdin = nil
	}
	if interactive {
		spec.Stdout, spec.Stderr = os.Stdout, os.Stderr
	} else {
		spec.Stdout = io.MultiWriter(os.Stderr, log)
		spec.Stderr = io.MultiWriter(os.Stderr, log)
		spec.OwnGroup = true
	}
	launched := time.Now()
	p, e := s.Procs.Start(context.Background(), spec)
	if e != nil {
		r, fe := s.Claims.Release(handle, "", id, "process did not start: "+e.Error())
		if fe != nil {
			return r, fe
		}
		return r, mission.Problem("process_start_failed", "%v", e)
	}
	pid := p.Pid()
	started, e := s.Ledger.Update(handle, func(r *mission.Record) error {
		a, e := r.State.HeldRun(id)
		if e != nil {
			return e
		}
		a.ProcessStarted(pid, filepath.Base(argv[0]))
		return nil
	})
	if e == nil {
		if err := s.Beats.Beat(id, time.Now()); err != nil {
			s.Ledger.Log(started, id, err)
		}
	}
	lost := make(chan error, 1)
	halted := make(chan struct{})
	if e != nil {
		lost <- e
		_ = p.Signal(syscall.SIGTERM)
	}
	sigs := make(chan os.Signal, 2)
	done := make(chan struct{})
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		tick := time.NewTicker(s.BeatEvery)
		defer tick.Stop()
		look := time.NewTicker(sessionLookEvery)
		defer look.Stop()
		if c.Attempt.SessionID != "" {
			look.Stop()
		}
		stop := func() {
			_ = p.Signal(syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = p.Signal(syscall.SIGKILL)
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
				if s.runStopped(handle, id) {
					close(halted)
					stop()
					return
				}
				if e := s.Claims.Beat(handle, id); e != nil {
					if d, ok := e.(*mission.DomainError); ok && d.Code == "claim_lost" {
						lost <- e
						stop()
						return
					}
				}
			case <-look.C:
				if s.recordSession(c, launched) {
					look.Stop()
				}
			case <-done:
				return
			}
		}
	}()
	waitErr := p.Wait()
	close(done)
	signal.Stop(sigs)
	_ = log.Sync()
	code := proc.ExitCode(waitErr)
	r, e := s.Ledger.Update(handle, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		if a.SessionID == "" {
			if hs, e := harness.Named(a.Harness); e == nil {
				a.UseSession(hs.DiscoverSession(a.Cwd, launched))
			}
		}
		a.Exited(code)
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
	if a, _ := mission.FindAttempt(&r.State, id); stopped || a != nil && a.Status == mission.AttemptStopped {
		return r, mission.Problem("run_stopped", "the general stopped %s; run %s keeps its claim and session for mission resume %s", handle, id, handle)
	}
	select {
	case e := <-lost:
		if a, _ := mission.FindAttempt(&r.State, id); a != nil && a.Status.Ended() {
			return r, nil
		}
		return r, e
	default:
	}
	if !interactive && p.Signal(0) == nil {
		return r, mission.Problem("needs_reconciliation", "tracked process exited, but descendants remain in process group %d; the claim is kept", pid)
	}
	if _, e := r.State.HeldRun(id); e != nil {
		return r, nil
	}
	if completeOnExit && waitErr == nil {
		brief, e := ledger.ReadBriefing(output, "complete")
		if e == nil {
			_, e = s.Completer.Complete(handle, c.Attempt.Step, verify.CompleteReq{Run: id, Briefing: brief, Note: "Run wrapper observed process exit"})
		}
		if e == nil {
			return s.Ledger.Load(handle)
		}
		if rel, re := s.Claims.Release(handle, "", id, "process exited without completing: "+e.Error()); re == nil {
			return rel, e
		}
	}
	rel, e := s.Claims.Release(handle, "", id, fmt.Sprintf("process exited with code %d without completing", code))
	if e != nil {
		return rel, e
	}
	if waitErr != nil {
		return rel, mission.Problem("process_failed", "agent process exited with code %d; the claim is released", code)
	}
	return rel, nil
}

const sessionLookEvery = time.Second

func (s *Runs) recordSession(c mission.Claim, launched time.Time) bool {
	hs, e := harness.Named(c.Attempt.Harness)
	if e != nil || hs.PresetSession != "" {
		return true
	}
	id, file := hs.DiscoverSession(c.Attempt.Cwd, launched)
	if id == "" {
		return false
	}
	_, e = s.Ledger.Update(c.Handle, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, c.Attempt.ID)
		if e == nil && a.SessionID == "" {
			a.UseSession(id, file)
		}
		return e
	})
	return e == nil
}

func (s *Runs) runStopped(h, id string) bool {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return false
	}
	a, e := mission.FindAttempt(&r.State, id)
	return e == nil && a.Status == mission.AttemptStopped
}

func (s *Runs) resumeMessage(r mission.Record, current, prev mission.Attempt) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Resuming %s %s: your last run (#%d) ended %s (%s).", r.Handle, current.Step, prev.Sequence, cmp.Or(prev.Ended, "without a clean stop"), prev.Status)
	if v := claims.LastFailed(prev); v != nil {
		fmt.Fprintf(&b, " Its last checks: %s.", mission.VerificationSummary(*v))
	}
	if commits := s.Worktree.CommitsSince(current.Cwd, cmp.Or(prev.Ended, prev.Started)); commits != "" {
		fmt.Fprintf(&b, " Commits since then:\n%s\n", commits)
	}
	fmt.Fprintf(&b, " Your run is now %s, with a new artifact path; the full brief is at $MISSION_BRIEF.\n", current.ID)
	d, _ := s.Files.Dir(r.Handle)
	b.WriteString(claims.FinishBlock(r.Handle, current.Step, filepath.Join(d, filepath.FromSlash(current.Artifact))))
	return b.String()
}

func (s *Runs) stoppedRunMessage(r mission.Record, a mission.Attempt) string {
	d, _ := s.Files.Dir(r.Handle)
	return fmt.Sprintf("The general stopped %s and has resumed it. Continue run %s on %s where you left off; the full brief is at $MISSION_BRIEF.\n", r.Handle, a.ID, a.Step) + claims.FinishBlock(r.Handle, a.Step, filepath.Join(d, filepath.FromSlash(a.Artifact)))
}
