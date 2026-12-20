package missions

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

const stateReady = "ready"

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
		row := StepRow{Handle: r.Handle, Step: st.ID, Title: st.Title, State: string(ss.Status)}
		if r.State.Ticket != nil {
			row.TicketURL = r.State.Ticket.URL
		}
		if nextErr == nil && next.ID == st.ID && ss.Status != mission.StepRunning {
			row.State = stateReady
		}
		if r.State.Status == ClosedStatus && ss.Status != mission.StepPassed {
			row.State = string(ClosedStatus)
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
				row.Review = cp.ID + " " + string(r.State.Checkpoints[cp.ID].Status)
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
	running := row.State == string(mission.StepRunning)
	pending := " " + string(mission.CheckpointPending)
	switch {
	case row.State == string(ClosedStatus):
	case running && row.Claim != ClaimLive && strings.Contains(row.Checks, ": "+string(mission.VerdictFailed)):
		line = "mission complete " + ref + " --brief FILE"
	case running && row.Claim == ClaimLive:
		line = "mission open " + ref
	case running && row.Claim == ClaimUnknown:
		line = "mission claim " + ref + " --take"
	case running:
		line = "mission claim " + ref
	case row.State == stateReady:
		line = "mission claim " + ref
		if a, e := mission.FindAttempt(&r.State, row.Run); e == nil && a.Status == mission.AttemptFailed && a.Sortie == r.State.Sortie {
			line = "mission retry " + ref + " --note TEXT"
		}
	case row.State == string(mission.StepFailed) && r.State.Status == mission.StatusFailed:
		line = "mission reopen " + r.Handle
	case row.State == string(mission.StepPassed) && strings.HasSuffix(row.Review, pending):
		line = mission.AcceptCommand(r.Handle, strings.TrimSuffix(row.Review, pending), "")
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
		if r.State.Status.Finished() {
			out = closedView(*r, true)
			return mission.ErrNoWrite
		}
		if e := r.Cancel(note, s.activeHeartbeat(*r)); e != nil {
			return e
		}
		out = closedView(*r, false)
		return nil
	})
	return out, e
}
