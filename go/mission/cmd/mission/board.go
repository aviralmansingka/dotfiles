package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

var stepIDPattern = regexp.MustCompile(`^[SC][0-9]{2,}$`)

func stepArgs(a platform.Args) (handle, step string, rest []string) {
	p := []string{}
	if len(a.Pos) > 1 {
		p = a.Pos[1:]
	}
	handle = os.Getenv("MISSION_HANDLE")
	switch {
	case len(p) > 0 && strings.Count(p[0], "/") == 2:
		i := strings.LastIndex(p[0], "/")
		return p[0][:i], p[0][i+1:], p[1:]
	case len(p) > 0 && strings.Contains(p[0], "/"):
		handle, p = p[0], p[1:]
	}
	if len(p) > 0 && stepIDPattern.MatchString(p[0]) {
		return handle, p[0], p[1:]
	}
	return handle, "", p
}

type stepRow struct {
	Handle      string  `json:"handle"`
	Step        string  `json:"step"`
	Title       string  `json:"title"`
	State       string  `json:"state"`
	Claim       string  `json:"claim,omitempty"`
	ClaimSince  string  `json:"claim_since,omitempty"`
	Run         string  `json:"run,omitempty"`
	Holder      string  `json:"holder,omitempty"`
	Harness     string  `json:"harness,omitempty"`
	Machine     string  `json:"machine,omitempty"`
	Checks      string  `json:"checks,omitempty"`
	Review      string  `json:"review,omitempty"`
	NextCommand *string `json:"next_command"`
}

func (s *App) board(scope, state string) ([]stepRow, error) {
	recs, e := s.list()
	if e != nil {
		return nil, e
	}
	out := []stepRow{}
	for _, r := range recs {
		if scope != "" && r.Handle != scope && r.Mission.Repo != scope {
			continue
		}
		if scope != r.Handle && r.State.Status == closedStatus {
			continue
		}
		for _, row := range s.rowsOf(r) {
			if state == "" || row.State == state || row.Claim == state {
				out = append(out, row)
			}
		}
	}
	if scope != "" && strings.Contains(scope, "/") && len(recs) > 0 {
		if _, e := s.load(scope); e != nil {
			return nil, e
		}
	}
	return out, nil
}

func (s *App) rowsOf(r mission.Record) []stepRow {
	next, nextErr := mission.NextStep(r.Mission, r.State)
	rows := []stepRow{}
	for _, st := range r.Mission.Steps {
		ss := r.State.Steps[st.ID]
		row := stepRow{Handle: r.Handle, Step: st.ID, Title: st.Title, State: ss.Status}
		if nextErr == nil && next.ID == st.ID && ss.Status != "running" {
			row.State = "ready"
		}
		if r.State.Status == closedStatus && ss.Status != "passed" {
			row.State = closedStatus
		}
		if a, e := mission.FindAttempt(&r.State, ss.Attempt); e == nil {
			v, _ := s.claimOf(*a)
			row.Claim, row.ClaimSince, row.Run, row.Holder, row.Harness, row.Machine = v.State, v.Since, a.ID, a.Agent, a.Harness, a.Machine
			if len(a.Verifications) > 0 {
				row.Checks = mission.VerificationSummary(a.Verifications[len(a.Verifications)-1])
			}
		}
		for _, cp := range r.Mission.Checkpoints {
			if cp.After == st.ID {
				row.Review = cp.ID + " " + r.State.Checkpoints[cp.ID].Status
			}
		}
		row.NextCommand = stepNext(r, row)
		rows = append(rows, row)
	}
	return rows
}

func stepNext(r mission.Record, row stepRow) *string {
	ref := r.Handle + " " + row.Step
	line := ""
	switch {
	case row.State == closedStatus:
	case row.State == "running" && row.Claim != claimLive && strings.Contains(row.Checks, ": failed"):
		line = "mission complete " + ref
	case row.State == "running" && row.Claim == claimLive:
		line = "mission open " + ref
	case row.State == "running" && row.Claim == claimUnknown:
		line = "mission claim " + ref + " --take"
	case row.State == "running":
		line = "mission claim " + ref
	case row.State == "ready":
		line = "mission claim " + ref
	case row.State == "failed":
		line = "mission reopen " + ref
	case row.State == "passed" && strings.HasSuffix(row.Review, " pending"):
		line = reviewLine(r.Handle, row.Step, "accept", "")
	}
	if line == "" {
		return nil
	}
	return &line
}

func reviewLine(h, step, decision, note string) string {
	if strings.TrimSpace(note) == "" {
		note = "Reviewed the evidence"
	}
	return fmt.Sprintf("mission review %s %s %s --note %q", h, step, decision, note)
}

func cmdBoard(a platform.Args, s *App) (any, error) {
	return s.board(a.At(1), a.Get("state"))
}

func cmdCreate(a platform.Args, s *App) (any, error) {
	h := a.At(1)
	file := platform.Fallback(a.Get("file"), a.Get("from"))
	if h == "" || file == "" {
		return nil, mission.Problem("usage", "create needs a handle and a brief: mission create REPO/SLUG --file brief.md")
	}
	b, e := os.ReadFile(file)
	if e != nil {
		return nil, e
	}
	repo, slug, e := mission.SplitHandle(h)
	if e != nil {
		return nil, e
	}
	m := mission.Mission{Repo: repo, Slug: slug, Kind: "research"}
	body, e := platform.ParseMarkdown(b, &m)
	if e != nil {
		return nil, e
	}
	m.Repo, m.Slug, m.Body = repo, slug, body
	d, e := s.Repo.Dir(h)
	if e != nil {
		return nil, e
	}
	if _, e := os.Stat(filepath.Join(d, "mission.md")); os.IsNotExist(e) {
		return s.create(m)
	}
	if p, e := s.Repo.EditPath(h); e == nil {
		if _, e := os.Stat(p); e == nil {
			if _, e := s.repair(h); e != nil {
				return nil, e
			}
		}
	}
	if e := s.rebaseline(h); e != nil {
		return nil, e
	}
	rev, e := revisionFlag(a.Get("revision"))
	if e != nil {
		return nil, e
	}
	r, e := s.editMission(h, m, rev, a.Has("reset"))
	if e != nil {
		return nil, e
	}
	return viewOf(r), nil
}

func (s *App) reopenStep(h, stepID string) (mission.Record, error) {
	return s.update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		if stepID == "" {
			stepID = r.State.Current
		}
		ss, ok := r.State.Steps[stepID]
		if !ok {
			return mission.Problem("not_found", "step %s not found", stepID)
		}
		if ss.Status != "failed" {
			return mission.Problem("not_failed", "%s is %s; only a failed step reopens", stepID, ss.Status)
		}
		ss.Status = "pending"
		r.State.Steps[stepID] = ss
		r.State.Status = "ready"
		return nil
	})
}

func (s *App) cancel(h, note string) (closedView, error) {
	if note = trimNote(note); note == "" {
		return closedView{}, mission.Problem("usage", "cancel needs --note TEXT: the record keeps why the mission stopped")
	}
	if _, e := s.update(h, func(r *mission.Record) error {
		if r.State.Active == "" || r.State.Status == closedStatus {
			return mission.ErrNoWrite
		}
		a, e := mission.FindAttempt(&r.State, r.State.Active)
		if e != nil {
			return e
		}
		s.endRun(r, a, claimReleased, "mission cancelled: "+note)
		r.State.Steps[a.Step] = mission.StepState{Status: "pending", Attempt: a.ID}
		return nil
	}); e != nil {
		return closedView{}, e
	}
	return s.close(h, note, true)
}

func (s *App) reviewStep(h, stepID, decision, note, actor string) (decisionOutcome, error) {
	r, e := s.load(h)
	if e != nil {
		return decisionOutcome{}, e
	}
	id := ""
	for _, cp := range r.Mission.Checkpoints {
		if cp.After == stepID || cp.ID == stepID {
			id = cp.ID
		}
	}
	if id == "" {
		return decisionOutcome{}, mission.Problem("not_found", "%s has no review after it", stepID)
	}
	out, e := s.decide(decisionRequest{Handle: h, ID: id, Decision: decision, Note: note, Actor: actor, Human: true})
	if d, ok := e.(*mission.DomainError); ok && d.Code == "evidence_changed" {
		if _, re := s.reopen(h, id, "evidence changed before the decision"); re != nil {
			return out, re
		}
		return out, mission.Problem("evidence_changed", "the evidence for %s changed since the review opened; the review now holds the new evidence. Look at it and decide again:\n  %s", stepID, reviewLine(h, stepID, decision, note))
	}
	return out, e
}

func cmdReviewStep(a platform.Args, s *App) (any, error) {
	h, step, rest := stepArgs(a)
	if len(rest) > 0 && rest[0] == "reopen" {
		return cmdReview(a, s)
	}
	if step == "" || len(rest) == 0 {
		return nil, mission.Problem("usage", "review needs a step and a decision: mission review REPO/SLUG STEP accept|revise --note TEXT")
	}
	out, e := s.reviewStep(h, step, rest[0], a.Get("note"), a.Get("actor"))
	if e != nil {
		return nil, e
	}
	return decisionView{recordView: viewOf(out.Record), AlreadyDecided: out.Already}, nil
}

var aliases = map[string]string{
	"new":        "mission create REPO/SLUG --file BRIEF",
	"step":       "mission create REPO/SLUG --file BRIEF, or mission steps REPO/SLUG",
	"record":     "mission complete REPO/SLUG STEP --evidence REF",
	"finish":     "mission complete REPO/SLUG STEP",
	"pickup":     "mission claim REPO/SLUG STEP",
	"abandon":    "mission release REPO/SLUG STEP",
	"repair":     "mission create REPO/SLUG --file BRIEF",
	"retry":      "mission reopen REPO/SLUG STEP",
	"checkpoint": "mission review REPO/SLUG STEP accept|revise --note TEXT",
	"close":      "mission cancel REPO/SLUG --note TEXT",
	"list":       "mission steps",
	"next":       "mission steps --state ready",
	"ready":      "mission steps --state ready",
	"show":       "mission steps REPO/SLUG",
}

func aliasNote(cmd string, a platform.Args) {
	if cmd == "review" && a.At(1) == "reopen" {
		deprecated("mission review reopen", "mission review REPO/SLUG STEP accept|revise --note TEXT")
		return
	}
	if replacement, ok := aliases[cmd]; ok {
		deprecated("mission "+cmd, replacement)
	}
}
