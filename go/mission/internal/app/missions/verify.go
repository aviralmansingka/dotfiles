package missions

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func (s *App) verify(h, id string) (mission.Record, error) {
	var current mission.Record
	var attempt mission.Attempt
	var st mission.Step
	var before mission.Snapshot
	host, _ := os.Hostname()
	run := mission.Verification{ID: mission.UID("verify-"), Started: mission.Now(), Runner: "mission/checks@" + host}
	_, e := s.Update(h, func(r *mission.Record) error {
		a, e := runFor(r, id)
		if e != nil {
			return e
		}
		if r.DefinitionHash != a.SpecHash {
			return mission.Problem("brief_changed", "mission changed since this attempt started")
		}
		st = attemptDefinition(*r, *a)
		if e := checkoutPresent(r.Handle, *a, st); e != nil {
			return e
		}
		before = s.subject(*r, *a, st)
		run.SubjectHash = before.Hash
		run.DefinitionHash = mission.DefinitionHash(st)
		for _, name := range mission.StepChecks(st) {
			run.Results = append(run.Results, mission.CheckResult{Check: name, Version: "1", Verdict: "not_run", At: run.Started, Summary: "Check has not run"})
		}
		a.Verifying = run.ID
		a.Verifications = append(a.Verifications, run)
		attempt = *a
		current = *r
		return nil
	})
	if e != nil {
		return current, e
	}
	logs := s.executeChecks(st, attempt.Cwd, before, &run)
	return s.Update(h, func(r *mission.Record) error {
		a, e := runFor(r, id)
		if e != nil {
			return e
		}
		if a.Verifying != run.ID {
			return mission.Problem("stale_attempt", "a newer check run replaced this one")
		}
		return s.recordVerification(r, a, st, &run, before, logs)
	})
}

func (s *App) executeChecks(st mission.Step, cwd string, before mission.Snapshot, run *mission.Verification) [][]byte {
	logs := make([][]byte, len(run.Results))
	blocked := false
	for i := range run.Results {
		res := &run.Results[i]
		res.At = mission.Now()
		if blocked {
			res.Summary = mission.BlockedSummary
			continue
		}
		name, advisory := mission.Advisory(res.Check)
		started := time.Now()
		if verdict, summary, ok := mission.PureCheck(name, before); ok {
			res.Verdict, res.Summary = verdict, summary
		} else if out, log, e := s.Checks.Run(name, cwd, before); e != nil {
			res.Verdict, res.Summary = "inconclusive", e.Error()
		} else {
			res.Verdict, res.Summary, logs[i] = out.Verdict, out.Summary, log
		}
		res.Duration = max(time.Millisecond, time.Since(started).Round(time.Millisecond))
		if mission.Blocks(res.Verdict) && !advisory {
			blocked = true
		}
	}
	return logs
}

func (s *App) recordVerification(r *mission.Record, a *mission.Attempt, st mission.Step, run *mission.Verification, before mission.Snapshot, logs [][]byte) error {
	after := s.subject(*r, *a, st)
	if after.Hash != before.Hash || after.ArtifactHash != before.ArtifactHash {
		for i := range run.Results {
			if run.Results[i].Verdict == "passed" {
				run.Results[i].Verdict = "inconclusive"
				run.Results[i].Summary = "Checked input changed during verification; rerun checks"
			}
		}
	} else if a.Briefing && before.ArtifactErr == nil {
		text := parseBriefing(string(before.Artifact)).text + checkBriefing(*run, logs)
		if e := s.writeBriefing(*r, a, text); e != nil {
			return e
		}
		before.ArtifactHash = mission.Digest([]byte(text))
		a.ArtifactHash = before.ArtifactHash
	}
	run.Ended = mission.Now()
	for i := range run.Results {
		res := &run.Results[i]
		rel := filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%03d", a.Sequence), "checks", run.ID, checkLogName(res.Check)))
		p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, rel)
		if e != nil {
			return e
		}
		b := []byte(fmt.Sprintf("check: %s\nversion: %s\nverdict: %s\nsubject: %s\nrunner: %s\nsummary: %s\n\n", res.Check, res.Version, res.Verdict, run.SubjectHash, run.Runner, res.Summary))
		b = append(b, logs[i]...)
		if e = s.Files.Write(p, b); e != nil {
			return e
		}
		res.Evidence = []mission.Evidence{{Path: rel, Hash: mission.Digest(b)}}
		if before.ArtifactErr == nil {
			res.Evidence = append(res.Evidence, mission.Evidence{Path: a.Artifact, Hash: before.ArtifactHash})
		}
	}
	for i := range a.Verifications {
		if a.Verifications[i].ID == run.ID {
			a.Verifications[i] = *run
		}
	}
	a.Verifying = ""
	a.Updated = mission.Now()
	a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "checks-completed", At: mission.Now(), Summary: mission.VerificationSummary(*run)})
	return nil
}

func checkLogName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	if safe := b.String(); safe != name {
		return safe + "-" + strings.TrimPrefix(mission.Digest([]byte(name)), "sha256:")[:8] + ".log"
	}
	return b.String() + ".log"
}

func checkoutPresent(h string, a mission.Attempt, st mission.Step) error {
	for _, name := range mission.StepChecks(st) {
		inner, _ := mission.Advisory(name)
		if _, _, pure := mission.PureCheck(inner, mission.Snapshot{}); pure {
			continue
		}
		if _, e := os.Stat(a.Cwd); e != nil {
			return mission.Problem("missing_checkout", "checks run in %s, which does not exist on this host; run them in a checkout with:\n  mission complete %s %s --cwd DIR", a.Cwd, h, a.Step)
		}
		return nil
	}
	return nil
}

func (s *App) CheckRun(h, id string) (any, error) {
	r, e := s.verify(h, id)
	if e != nil {
		return nil, e
	}
	attempt, _ := mission.FindAttempt(&r.State, id)
	last := attempt.Verifications[len(attempt.Verifications)-1]
	passed := mission.AllPassed(last, attemptDefinition(r, *attempt))
	v := map[string]any{"handle": h, "attempt": id, "passed": passed, "verification": last}
	if !passed {
		return v, mission.Problem("checks_failed", "required checks did not pass: %s", mission.VerificationSummary(last))
	}
	return v, nil
}
