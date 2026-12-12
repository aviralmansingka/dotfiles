package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func listedAttempt(r mission.Record) *mission.Attempt {
	if r.State.Active == "" {
		return nil
	}
	a, e := mission.FindAttempt(&r.State, r.State.Active)
	if e != nil {
		return nil
	}
	return a
}

func attemptLine(r mission.Record) string {
	a := listedAttempt(r)
	if a == nil {
		return "No active attempt: the ledger lists none. Claim the step before editing."
	}
	return fmt.Sprintf("Attempt %s on step %s is %s.", a.ID, a.Step, a.Status)
}

func stepBrief(r mission.Record, st mission.Step) string {
	text := assignedBrief(r.Mission, st)
	if a := listedAttempt(r); a != nil {
		if a.Brief != "" {
			text = a.Brief
		}
		if h, e := harnessNamed(a.Harness); e == nil && h.DecisionReply != "" {
			text += "\n" + h.DecisionReply + "\n"
		}
	}
	thread := "THREAD_ID"
	if id := r.State.Steps[st.ID].ThreadID; id != 0 {
		thread = fmt.Sprint(id)
	}
	return text + "\n" + attemptLine(r) + fmt.Sprintf("\nPost a progress reply in your step thread every %s: mission reply %s TEXT --label kind=progress. Find the thread with mission read m/%s --label step=%s --label kind=thread. Attach files with repeatable --evidence PATH; completion reuses them. Judges reply with --label kind=verdict --label verdict=pass or --label verdict=fail.\n", span(r.Mission.UpdateEvery()), thread, r.Handle, st.ID)
}

func stepContext(r mission.Record) string {
	if a := listedAttempt(r); a != nil {
		return stepBrief(r, attemptDefinition(r, *a))
	}
	return strings.Join(driverLines(r), "\n") + "\n"
}

func driverLines(r mission.Record) []string {
	lines := []string{fmt.Sprintf("Mission %s is %s.", r.Handle, r.State.Status)}
	a := listedAttempt(r)
	switch {
	case a != nil:
		lines = append(lines, attemptLine(r))
	case r.State.Current != "":
		lines = append(lines, fmt.Sprintf("%s, the current step, is %s. %s",
			r.State.Current, r.State.Steps[r.State.Current].Status, attemptLine(r)))
	default:
		lines = append(lines, attemptLine(r))
	}
	if cmd := nextCommand(r); cmd != nil {
		return append(lines, "The next command: "+*cmd)
	}
	if a == nil && r.State.Pending == "" && r.State.Status != closedStatus {
		lines = append(lines, "Inspect the board with mission steps. The captain runs eligible steps; do not modify code while no step is active.")
	}
	return lines
}

type contextView struct {
	recordView
	Context string    `json:"context"`
	Driver  []string  `json:"driver"`
	Graph   stepGraph `json:"graph"`
}

func contextOf(r mission.Record) contextView {
	return contextView{recordView: viewOf(r), Context: stepContext(r), Driver: driverLines(r), Graph: graphOf(stepRows(r))}
}

func (s *App) emitClaim(r mission.Record, a mission.Attempt) (mission.Claim, error) {
	listed := r.State.Claim(a.Step)
	if listed == nil || listed.ID != a.ID {
		return mission.Claim{}, mission.Problem("stale_attempt", "attempt %s is not the attempt the ledger lists", a.ID)
	}
	r.State.Active, r.State.Current = a.ID, a.Step
	d, e := s.Repo.Dir(r.Handle)
	if e != nil {
		return mission.Claim{}, e
	}
	st := attemptDefinition(r, a)
	brief := filepath.Join(d, "artifacts", fmt.Sprintf("%03d", a.Sequence), "brief.md")
	text := stepBrief(r, st) + s.previousRuns(r, a) + finishBlock(r.Handle, a.Step, filepath.Join(d, filepath.FromSlash(a.Artifact)))
	if e = os.MkdirAll(filepath.Dir(brief), 0o700); e != nil {
		return mission.Claim{}, e
	}
	if e = platform.AtomicWrite(brief, []byte(text)); e != nil {
		return mission.Claim{}, e
	}
	artifact := filepath.Join(d, filepath.FromSlash(a.Artifact))
	env := map[string]string{
		"MISSION_VAULT": s.Repo.VaultPath(), "MISSION_HANDLE": r.Handle, "MISSION_RUN": listed.ID, "MISSION_ATTEMPT": listed.ID,
		"MISSION_ARTIFACT": artifact, "MISSION_BRIEF": brief, "MISSION_STEP": a.Step,
	}
	if role, e := mission.RoleOf(a.Agent); e == nil && role != mission.RoleGeneral && role != mission.RoleCommander {
		env["MISSION_ACTOR"] = a.Agent
	}
	return mission.Claim{Handle: r.Handle, Step: st, Attempt: a, Context: text, Driver: driverLines(r), Environment: env}, nil
}

func (s *App) previousRuns(r mission.Record, current mission.Attempt) string {
	var b strings.Builder
	first := ""
	var failed *mission.Attempt
	for i := range r.State.Attempts {
		a := r.State.Attempts[i]
		if a.Step != current.Step || a.ID == current.ID || a.Sequence > current.Sequence {
			continue
		}
		if first == "" {
			first = a.Started
			b.WriteString("\n## Previous runs\n")
		}
		fmt.Fprintf(&b, "\n- run #%d · %s · %s · %s · started %s", a.Sequence, platform.Fallback(a.Harness, "no harness"), platform.Fallback(a.Agent, "unknown"), a.Status, a.Started)
		if a.Ended != "" {
			fmt.Fprintf(&b, " · ended %s", a.Ended)
		}
		b.WriteString("\n")
		for _, p := range a.Progress {
			fmt.Fprintf(&b, "  - %s: %s\n", p.Status, p.Summary)
		}
		if lastFailed(a) != nil {
			failed = &r.State.Attempts[i]
		}
	}
	if first == "" {
		return ""
	}
	if failed != nil {
		v := lastFailed(*failed)
		fmt.Fprintf(&b, "\n### Last failed checks (run #%d)\n%s\n", failed.Sequence, mission.VerificationSummary(*v))
		for _, res := range v.Results {
			if _, advisory := mission.Advisory(res.Check); res.Verdict == "passed" || res.Summary == mission.BlockedSummary || advisory || len(res.Evidence) == 0 {
				continue
			}
			if p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, res.Evidence[0].Path); e == nil {
				if log, e := platform.BoundedFile(p, 1<<20); e == nil {
					fmt.Fprintf(&b, "\n%s (tail):\n```\n%s\n```\n", res.Check, tail(string(log), 30))
				}
			}
		}
	}
	if commits := commitsSince(current.Cwd, first); commits != "" {
		fmt.Fprintf(&b, "\n### Commits on the branch since the step started\n%s\n", commits)
	}
	return b.String()
}

func lastFailed(a mission.Attempt) *mission.Verification {
	for i := len(a.Verifications) - 1; i >= 0; i-- {
		v := a.Verifications[i]
		if v.Ended != "" && !mission.AllPassed(v, attemptDefinition(mission.Record{}, a)) {
			return &a.Verifications[i]
		}
	}
	return nil
}

func tail(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func commitsSince(cwd, since string) string {
	if cwd == "" || since == "" {
		return ""
	}
	out, e := exec.Command("git", "-C", cwd, "log", "--oneline", "-n", "20", "--since="+since).Output()
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (s *App) resumeMessage(r mission.Record, current, prev mission.Attempt) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Resuming %s %s: your last run (#%d) ended %s (%s).", r.Handle, current.Step, prev.Sequence, platform.Fallback(prev.Ended, "without a clean stop"), prev.Status)
	if v := lastFailed(prev); v != nil {
		fmt.Fprintf(&b, " Its last checks: %s.", mission.VerificationSummary(*v))
	}
	if commits := commitsSince(current.Cwd, platform.Fallback(prev.Ended, prev.Started)); commits != "" {
		fmt.Fprintf(&b, " Commits since then:\n%s\n", commits)
	}
	fmt.Fprintf(&b, " Your run is now %s, with a new artifact path; the full brief is at $MISSION_BRIEF.\n", current.ID)
	d, _ := s.Repo.Dir(r.Handle)
	b.WriteString(finishBlock(r.Handle, current.Step, filepath.Join(d, filepath.FromSlash(current.Artifact))))
	return b.String()
}

func (s *App) stoppedRunMessage(r mission.Record, a mission.Attempt) string {
	d, _ := s.Repo.Dir(r.Handle)
	return fmt.Sprintf("The general stopped %s and has resumed it. Continue run %s on %s where you left off; the full brief is at $MISSION_BRIEF.\n", r.Handle, a.ID, a.Step) + finishBlock(r.Handle, a.Step, filepath.Join(d, filepath.FromSlash(a.Artifact)))
}

func finishBlock(h, step, artifact string) string {
	return fmt.Sprintf("\n## Finish\nWrite a Markdown briefing to %s with headings Outcome, Summary, Changes, and Evidence. Keep evidence files in the vault. The CLI adds Checks.\nCommit your changes on the step branch, then run:\n  mission complete %s %s --brief %s\nA failed required check keeps your claim. Fix the cause and run complete again. If you cannot finish, add Cause, What was tried, and Next time to the briefing and run:\n  mission fail %s %s --brief %s\n", artifact, h, step, shellQuote(artifact), h, step, shellQuote(artifact))
}
