package claims

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func attemptLine(r mission.Record) string {
	a := r.State.Listed()
	if a == nil {
		return "No active attempt: the ledger lists none. Claim the step before editing."
	}
	return fmt.Sprintf("Attempt %s on step %s is %s.", a.ID, a.Step, a.Status)
}

func stepBrief(r mission.Record, st mission.Step) string {
	text := mission.AssignedBrief(r.Mission, st)
	if a := r.State.Listed(); a != nil {
		if a.Brief != "" {
			text = a.Brief
		}
		if h, e := harness.Named(a.Harness); e == nil && h.Guidance != "" {
			text += "\n" + h.Guidance + "\n"
		}
	}
	thread := "THREAD_ID"
	if id := r.State.Steps[st.ID].ThreadID; id != 0 {
		thread = fmt.Sprint(id)
	}
	return text + "\n" + attemptLine(r) + fmt.Sprintf("\nPost a progress reply in your step thread every %s: mission reply %s TEXT --label kind=progress. Find the thread with mission read m/%s --label step=%s --label kind=thread. Attach files with repeatable --evidence PATH; completion reuses them. Judges reply with --label kind=verdict --label verdict=pass or --label verdict=fail.\n", ledger.Span(r.Mission.UpdateEvery()), thread, r.Handle, st.ID)
}

func stepContext(r mission.Record) string {
	if a := r.State.Listed(); a != nil {
		return stepBrief(r, r.AttemptDefinition(*a))
	}
	return strings.Join(driverLines(r), "\n") + "\n"
}

func driverLines(r mission.Record) []string {
	lines := []string{fmt.Sprintf("Mission %s is %s.", r.Handle, r.State.Status)}
	a := r.State.Listed()
	switch {
	case a != nil:
		lines = append(lines, attemptLine(r))
	case r.State.Current != "":
		lines = append(lines, fmt.Sprintf("%s, the current step, is %s. %s",
			r.State.Current, r.State.Steps[r.State.Current].Status, attemptLine(r)))
	default:
		lines = append(lines, attemptLine(r))
	}
	if cmd := ledger.NextCommand(r); cmd != nil {
		return append(lines, "The next command: "+*cmd)
	}
	if a == nil && r.State.Pending == "" && r.State.Status != ledger.ClosedStatus {
		lines = append(lines, "Inspect the board with mission steps. The captain runs eligible steps; do not modify code while no step is active.")
	}
	return lines
}

type ContextView struct {
	ledger.RecordView
	Context string   `json:"context"`
	Driver  []string `json:"driver"`
}

func ContextOf(r mission.Record, run string) ContextView {
	mine := r
	if a, e := r.State.HeldRun(run); e == nil {
		mine.State.Active, mine.State.Current = a.ID, a.Step
	}
	return ContextView{RecordView: ledger.View(r), Context: stepContext(mine), Driver: driverLines(mine)}
}

func (s *Claims) EmitClaim(r mission.Record, a mission.Attempt) (mission.Claim, error) {
	listed := r.State.Claim(a.Step)
	if listed == nil || listed.ID != a.ID {
		return mission.Claim{}, mission.Problem("stale_attempt", "attempt %s is not the attempt the ledger lists", a.ID)
	}
	r.State.Active, r.State.Current = a.ID, a.Step
	d, e := s.Files.Dir(r.Handle)
	if e != nil {
		return mission.Claim{}, e
	}
	st := r.AttemptDefinition(a)
	brief := filepath.Join(d, "artifacts", fmt.Sprintf("%03d", a.Sequence), "brief.md")
	text := stepBrief(r, st) + s.standingRules(r) + s.previousRuns(r, a) + FinishBlock(r.Handle, a.Step, filepath.Join(d, filepath.FromSlash(a.Artifact)))
	if e = os.MkdirAll(filepath.Dir(brief), 0o700); e != nil {
		return mission.Claim{}, e
	}
	if e = s.Files.Write(brief, []byte(text)); e != nil {
		return mission.Claim{}, e
	}
	artifact := filepath.Join(d, filepath.FromSlash(a.Artifact))
	env := map[string]string{
		"MISSION_HANDLE": r.Handle, "MISSION_RUN": listed.ID, "MISSION_ATTEMPT": listed.ID,
		"MISSION_ARTIFACT": artifact, "MISSION_BRIEF": brief, "MISSION_STEP": a.Step,
	}
	for _, kv := range ledger.StateEnv(s.Files.Root()) {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	if role, e := mission.RoleOf(a.Agent); e == nil && role != mission.RoleGeneral && role != mission.RoleCommander {
		env["MISSION_ACTOR"] = a.Agent
	}
	return mission.Claim{Handle: r.Handle, Step: st, Attempt: a, Context: text, Driver: driverLines(r), Environment: env}, nil
}

func (s *Claims) standingRules(r mission.Record) string {
	if s.Rules == nil {
		return ""
	}
	if rules := s.Rules(r); rules != "" {
		return "\n" + rules + "\n"
	}
	return ""
}

func (s *Claims) previousRuns(r mission.Record, current mission.Attempt) string {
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
		fmt.Fprintf(&b, "\n- run #%d · %s · %s · %s · started %s", a.Sequence, cmp.Or(a.Harness, "no harness"), cmp.Or(a.Agent, "unknown"), a.Status, a.Started)
		if a.Ended != "" {
			fmt.Fprintf(&b, " · ended %s", a.Ended)
		}
		b.WriteString("\n")
		for _, p := range a.Progress {
			fmt.Fprintf(&b, "  - %s: %s\n", p.Status, p.Summary)
		}
		if LastFailed(a) != nil {
			failed = &r.State.Attempts[i]
		}
	}
	if first == "" {
		return ""
	}
	if failed != nil {
		v := LastFailed(*failed)
		fmt.Fprintf(&b, "\n### Last failed checks (run #%d)\n%s\n", failed.Sequence, mission.VerificationSummary(*v))
		for _, res := range v.Results {
			if _, advisory := mission.Advisory(res.Check); res.Verdict == mission.VerdictPassed || res.Summary == mission.BlockedSummary || advisory || len(res.Evidence) == 0 {
				continue
			}
			if p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, res.Evidence[0].Path); e == nil {
				if log, e := ledger.BoundedFile(p, 1<<20); e == nil {
					fmt.Fprintf(&b, "\n%s (tail):\n```\n%s\n```\n", res.Check, tail(string(log), 30))
				}
			}
		}
	}
	if commits := s.Worktree.CommitsSince(current.Cwd, first); commits != "" {
		fmt.Fprintf(&b, "\n### Commits on the branch since the step started\n%s\n", commits)
	}
	return b.String()
}

func LastFailed(a mission.Attempt) *mission.Verification {
	for i := len(a.Verifications) - 1; i >= 0; i-- {
		v := a.Verifications[i]
		if v.Ended != "" && !mission.AllPassed(v, mission.Record{}.AttemptDefinition(a)) {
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

func FinishBlock(h, step, artifact string) string {
	return fmt.Sprintf("\n## Finish\nWrite a Markdown briefing to %s with headings Outcome, Summary, Changes, and Evidence. Keep evidence files in the vault. The CLI adds Checks.\nCommit your changes on the step branch, then run:\n  mission complete %s %s --brief %s\nA failed required check keeps your claim. Fix the cause and run complete again. If you cannot finish, add Cause, What was tried, and Next time to the briefing and run:\n  mission fail %s %s --brief %s\n", artifact, h, step, ledger.ShellQuote(artifact), h, step, ledger.ShellQuote(artifact))
}
