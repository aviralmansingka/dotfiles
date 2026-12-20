package missions

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

type StepRow struct {
	Handle      string  `json:"handle"`
	TicketURL   string  `json:"ticket_url,omitempty"`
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

func (s *App) Board(scope, state string) ([]StepRow, error) {
	recs, e := s.list()
	if e != nil {
		return nil, e
	}
	out := []StepRow{}
	for _, r := range recs {
		if scope != "" && r.Handle != scope && r.Mission.Repo != scope {
			continue
		}
		if scope != r.Handle && r.State.Status == ClosedStatus {
			continue
		}
		for _, row := range s.rowsOf(r) {
			if state == "" || row.State == state || row.Claim == state {
				out = append(out, row)
			}
		}
	}
	if scope != "" && strings.Contains(scope, "/") && len(recs) > 0 {
		if _, e := s.Load(scope); e != nil {
			return nil, e
		}
	}
	return out, nil
}

func (s *App) rowsOf(r mission.Record) []StepRow {
	next, nextErr := mission.NextStep(r.Mission, r.State)
	rows := []StepRow{}
	for _, st := range r.Mission.Steps {
		ss := r.State.Steps[st.ID]
		row := StepRow{Handle: r.Handle, Step: st.ID, Title: st.Title, State: ss.Status}
		if r.State.Ticket != nil {
			row.TicketURL = r.State.Ticket.URL
		}
		if nextErr == nil && next.ID == st.ID && ss.Status != "running" {
			row.State = "ready"
		}
		if r.State.Status == ClosedStatus && ss.Status != "passed" {
			row.State = ClosedStatus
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

func stepNext(r mission.Record, row StepRow) *string {
	ref := r.Handle + " " + row.Step
	line := ""
	switch {
	case row.State == ClosedStatus:
	case row.State == "running" && row.Claim != ClaimLive && strings.Contains(row.Checks, ": failed"):
		line = "mission complete " + ref + " --brief FILE"
	case row.State == "running" && row.Claim == ClaimLive:
		line = "mission open " + ref
	case row.State == "running" && row.Claim == ClaimUnknown:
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

func (s *App) BoardRecord(scope string) (any, error) {
	if !strings.Contains(scope, "/") {
		return s.ListViews()
	}
	r, e := s.Load(scope)
	if e != nil {
		return nil, e
	}
	out := contextOf(r)
	out.PendingAsks = s.AskCount(r)
	return out, nil
}

func (s *App) Cancel(h, note string) (ClosedView, error) {
	if note = trimNote(note); note == "" {
		return ClosedView{}, mission.Problem("usage", "cancel needs --note TEXT: the record keeps why the mission stopped")
	}
	var out ClosedView
	_, e := s.Update(h, func(r *mission.Record) error {
		if Finished(r.State.Status) {
			out = ClosedView{Handle: h, Status: r.State.Status, ClosedAt: r.State.ClosedAt, CloseNote: r.State.CloseNote, Already: true}
			return mission.ErrNoWrite
		}
		if r.State.Active != "" {
			a, e := mission.FindAttempt(&r.State, r.State.Active)
			if e != nil {
				return e
			}
			s.endRun(r, a, ClaimReleased, "mission canceled: "+note)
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
		out = ClosedView{Handle: h, Status: r.State.Status, ClosedAt: r.State.ClosedAt, CloseNote: note}
		return nil
	})
	return out, e
}
