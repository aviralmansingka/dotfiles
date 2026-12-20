package missions

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

type JudgeRef struct {
	ID   string
	File string
}

func isJudge(actor string) bool { return strings.HasPrefix(strings.ToLower(actor), "judge") }

func (s *App) Progress(h, id, actor string, p mission.Progress, paths []string, judges ...JudgeRef) (mission.Record, error) {
	actor = strings.TrimSpace(actor)
	if p.ID == "" || p.Summary == "" || len(p.Summary)+len(p.Next)+len(p.Blocker) > 8000 || len(paths) > 16 {
		return mission.Record{}, mission.Problem("usage", "progress needs a stable event-id, summary, and at most 16 evidence paths (8000 characters total)")
	}
	if len(actor) > 64 {
		return mission.Record{}, mission.Problem("usage", "--actor names one trooper in at most 64 characters")
	}
	if p.Status != "working" && p.Status != "blocked" && p.Status != "needs-input" && p.Status != "ready" {
		return mission.Record{}, mission.Problem("usage", "progress status must be working, blocked, needs-input, or ready")
	}
	if (p.Status == "blocked" || p.Status == "needs-input") && p.Blocker == "" {
		return mission.Record{}, mission.Problem("usage", "blocked progress needs --blocker")
	}
	var judge *JudgeRef
	if isJudge(actor) {
		j := JudgeRef{}
		if len(judges) > 0 {
			j = judges[0]
		}
		j.ID, j.File = strings.TrimSpace(j.ID), strings.TrimSpace(j.File)
		if j.ID == "" {
			return mission.Record{}, mission.Problem("usage", "a judge progress needs --session-id naming the judge session")
		}
		if len(j.ID) > 256 || len(j.File) > 4096 {
			return mission.Record{}, mission.Problem("usage", "judge session id or file is too long")
		}
		judge = &j
	}
	request, _ := json.Marshal(struct {
		P     mission.Progress
		Paths []string
		Actor string    `json:",omitempty"`
		Judge *JudgeRef `json:",omitempty"`
	}{p, paths, actor, judge})
	finger := mission.Digest(request)
	return s.Update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		for _, old := range a.Progress {
			if old.ID == p.ID {
				if old.Fingerprint != finger {
					return mission.Problem("event_conflict", "progress id reused with different content")
				}
				return nil
			}
		}
		if _, e := runFor(r, id); e != nil {
			return e
		}
		if len(a.Progress) >= 1024 {
			return mission.Problem("event_limit", "attempt progress limit reached")
		}
		if judge != nil && len(a.Events) >= 4096 {
			return mission.Problem("event_limit", "attempt event limit reached")
		}
		for _, path := range paths {
			prefix := fmt.Sprintf("artifacts/%03d/", a.Sequence)
			if !strings.HasPrefix(path, prefix) || filepath.ToSlash(filepath.Clean(path)) != path {
				return mission.Problem("invalid_evidence", "evidence must be relative to this attempt: %s", prefix)
			}
			full, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, path)
			if e != nil {
				return e
			}
			b, e := readBounded(full, 16<<20)
			if e != nil {
				return e
			}
			p.Evidence = append(p.Evidence, mission.Evidence{Path: path, Hash: mission.Digest(b)})
		}
		p.At, p.Fingerprint = mission.Now(), finger
		a.Progress = append(a.Progress, p)
		appendReport(a, p, actor)
		appendJudgeEvent(a, p, judge)
		a.Updated = p.At
		r.State.Status = "running"
		if p.Status == "blocked" || p.Status == "needs-input" {
			r.State.Status = "waiting"
		}
		return nil
	})
}

func appendJudgeEvent(a *mission.Attempt, p mission.Progress, judge *JudgeRef) {
	if judge == nil {
		return
	}
	a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "judge", At: p.At, SessionID: judge.ID, SessionFile: judge.File, Tool: "mission", Summary: "verdict row " + p.ID})
}

func appendReport(a *mission.Attempt, p mission.Progress, actor string) {
	if actor == "" {
		return
	}
	report := mission.Report{ID: p.ID, Trooper: actor, Status: p.Status, Summary: p.Summary, Next: p.Next, At: p.At}
	for i, old := range a.Reports {
		if old.Trooper == actor {
			a.Reports[i] = report
			return
		}
	}
	a.Reports = append(a.Reports, report)
}
