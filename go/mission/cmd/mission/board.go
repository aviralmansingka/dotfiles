package main

import (
	"errors"
	"fmt"
	"os"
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
	Handle      string   `json:"handle"`
	TicketURL   string   `json:"ticket_url,omitempty"`
	Step        string   `json:"step"`
	Title       string   `json:"title"`
	State       string   `json:"state"`
	Needs       []string `json:"needs"`
	WaitingOn   []string `json:"waiting_on,omitempty"`
	Status      string   `json:"status"`
	Readiness   string   `json:"readiness"`
	Claim       string   `json:"claim,omitempty"`
	ClaimSince  string   `json:"claim_since,omitempty"`
	Run         string   `json:"run,omitempty"`
	Holder      string   `json:"holder,omitempty"`
	Harness     string   `json:"harness,omitempty"`
	Machine     string   `json:"machine,omitempty"`
	Checks      string   `json:"checks,omitempty"`
	Review      string   `json:"review,omitempty"`
	NextCommand *string  `json:"next_command"`
}

type stepNode struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	State     string   `json:"state"`
	Needs     []string `json:"needs"`
	WaitingOn []string `json:"waiting_on,omitempty"`
}

type stepEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type stepGraph struct {
	Nodes []stepNode `json:"nodes"`
	Edges []stepEdge `json:"edges"`
}

func (r stepRow) node() stepNode {
	state := r.State
	if r.State == mission.StatusReady && r.Status == "needs_changes" {
		state = r.Status
	}
	return stepNode{ID: r.Step, Title: r.Title, State: state, Needs: r.Needs, WaitingOn: r.WaitingOn}
}

func graphOf(rows []stepRow) stepGraph {
	g := stepGraph{Nodes: make([]stepNode, 0, len(rows)), Edges: []stepEdge{}}
	for _, row := range rows {
		g.Nodes = append(g.Nodes, row.node())
		for _, need := range row.Needs {
			g.Edges = append(g.Edges, stepEdge{From: need, To: row.Step})
		}
	}
	return g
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
			if state == "" || row.State == state || row.Status == state || row.Claim == state {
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

func stepRows(r mission.Record) []stepRow {
	ready, blocked := mission.DependencyState(r.Mission, r.State)
	rows := []stepRow{}
	for _, st := range r.Mission.Steps {
		ss := r.State.Steps[st.ID]
		row := stepRow{Handle: r.Handle, Step: st.ID, Title: st.Title, State: ss.Status, Needs: st.Needs, Status: ss.Status, Readiness: mission.StatusWaiting}
		if r.State.Ticket != nil {
			row.TicketURL = r.State.Ticket.URL
		}
		if ready[st.ID] {
			row.Readiness = mission.StatusReady
		}
		if ss.Status == "pending" || ready[st.ID] {
			row.State = row.Readiness
		}
		if r.State.Status == closedStatus && !ss.Passed() {
			row.State = closedStatus
		}
		if row.State == mission.StatusWaiting {
			for _, need := range st.Needs {
				if blocked[need] {
					row.WaitingOn = append(row.WaitingOn, need)
				}
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func (s *App) rowsOf(r mission.Record) []stepRow {
	rows := stepRows(r)
	for i := range rows {
		row := &rows[i]
		ss := r.State.Steps[row.Step]
		if a, e := mission.FindAttempt(&r.State, ss.Attempt); e == nil {
			v, _ := s.claimOf(*a)
			row.Claim, row.ClaimSince, row.Run, row.Holder, row.Harness, row.Machine = v.State, v.Since, a.ID, a.Agent, a.Harness, a.Machine
			if len(a.Verifications) > 0 {
				row.Checks = mission.VerificationSummary(a.Verifications[len(a.Verifications)-1])
			}
		}
		if ss.MergeError != "" {
			row.Checks = ss.MergeError
		}
		for _, cp := range r.Mission.Checkpoints {
			if cp.After == row.Step {
				row.Review = cp.ID + " " + r.State.Checkpoints[cp.ID].Status
			}
		}
		row.NextCommand = stepNext(r, *row)
	}
	return rows
}

func stepNext(r mission.Record, row stepRow) *string {
	ref := r.Handle + " " + row.Step
	line := ""
	switch {
	case row.State == closedStatus:
	case row.State == "needs_changes", row.State == "running" && row.Claim != claimLive && strings.Contains(row.Checks, ": failed"):
		line = "mission complete " + ref + " --brief FILE"
	case row.State == "running" && row.Claim == claimLive:
		line = "mission open " + ref
	case row.State == "running" && row.Claim == claimUnknown:
		line = "mission claim " + ref + " --take"
	case row.State == "running":
		line = "mission claim " + ref
	case row.State == "ready":
		line = "mission claim " + ref
		if a, e := mission.FindAttempt(&r.State, row.Run); e == nil && a.Status == "failed" && a.Sortie == r.State.Sortie {
			line = "mission retry " + ref + " --note TEXT"
		}
	case row.State == "failed" && r.State.Status == mission.StatusFailed:
		line = "mission reopen " + r.Handle
	case row.State == "passed" && strings.HasSuffix(row.Review, " pending"):
		line = decisionLine(r.Handle, strings.TrimSuffix(row.Review, " pending"), "accept", "")
	}
	if line == "" {
		return nil
	}
	return &line
}

func cmdBoard(a platform.Args, s *App) (any, error) {
	if !a.Has("record") {
		return s.board(a.At(1), a.Get("state"))
	}
	if h := a.At(1); strings.Contains(h, "/") {
		r, e := s.load(h)
		if e != nil {
			return nil, e
		}
		out := contextOf(r)
		out.PendingAsks = s.askCount(r)
		return out, nil
	}
	return s.listViews()
}

func cmdDefine(a platform.Args, s *App) (any, error) {
	h := a.At(1)
	file := a.Get("file")
	if h == "" || file == "" {
		return nil, mission.Problem("usage", "define needs a handle and a brief: mission define REPO/SLUG --file brief.md")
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
	for _, warning := range mission.DeprecationWarnings(m) {
		fmt.Fprintln(os.Stderr, "warning: "+warning)
	}
	var problem *mission.DomainError
	if _, e := s.Repo.Read(h); errors.As(e, &problem) && problem.Code == "not_found" {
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
	r, e := s.editMission(h, m, rev, false)
	if e != nil {
		return nil, e
	}
	return viewOf(r), nil
}

func (s *App) cancel(h, note string) (closedView, error) {
	if note = trimNote(note); note == "" {
		return closedView{}, mission.Problem("usage", "cancel needs --note TEXT: the record keeps why the mission stopped")
	}
	var out closedView
	_, e := s.update(h, func(r *mission.Record) error {
		if finished(r.State.Status) {
			out = closedView{Handle: h, Status: r.State.Status, ClosedAt: r.State.ClosedAt, CloseNote: r.State.CloseNote, Already: true}
			return mission.ErrNoWrite
		}
		for i := range r.State.Attempts {
			a := &r.State.Attempts[i]
			if !r.State.Holds(*a) {
				continue
			}
			s.endRun(r, a, claimReleased, "mission canceled: "+note)
			ss := r.State.Steps[a.Step]
			ss.Status = "pending"
			r.State.Steps[a.Step] = ss
		}
		state, e := mission.Transition(*r, mission.Move{Event: "cancel", At: mission.Now()}, "general")
		if e != nil {
			return e
		}
		r.State = state
		r.State.ClosedAt, r.State.CloseNote = mission.Now(), note
		out = closedView{Handle: h, Status: r.State.Status, ClosedAt: r.State.ClosedAt, CloseNote: note}
		return nil
	})
	return out, e
}
