package views

import (
	"slices"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/git"
	"mission.local/prototype/internal/ports/missions"
)

type Asks interface {
	Count(mission.Record) int
}

type Views struct {
	Ledger *ledger.Ledger
	Claims *claims.Claims
	Asks   Asks
	Repos  missions.Registry
	Host   git.Host
}

const StateReady = "ready"

type StepRow struct {
	Handle      string   `json:"handle"`
	TicketURL   string   `json:"ticket_url,omitempty"`
	Step        string   `json:"step"`
	Title       string   `json:"title"`
	State       string   `json:"state"`
	Needs       []string `json:"needs,omitempty"`
	WaitingOn   []string `json:"waiting_on,omitempty"`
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

func (s *Views) Board(scope, state string) ([]StepRow, error) {
	recs, e := s.Ledger.List()
	if e != nil {
		return nil, e
	}
	out := []StepRow{}
	for _, r := range recs {
		if scope != "" && r.Handle != scope && r.Mission.Repo != scope {
			continue
		}
		if scope != r.Handle && r.State.Status == ledger.ClosedStatus {
			continue
		}
		for _, row := range s.rowsOf(r) {
			if state == "" || row.State == state || row.Claim == state {
				out = append(out, row)
			}
		}
	}
	if scope != "" && strings.Contains(scope, "/") && len(recs) > 0 {
		if _, e := s.Ledger.Load(scope); e != nil {
			return nil, e
		}
	}
	return out, nil
}

func (s *Views) Rows(r mission.Record) []StepRow { return s.rowsOf(r) }

func (s *Views) rowsOf(r mission.Record) []StepRow {
	rows := []StepRow{}
	for i, st := range r.Mission.Steps {
		ss := r.State.Steps[st.ID]
		row := StepRow{Handle: r.Handle, Step: st.ID, Title: st.Title, State: string(ss.Status), Needs: r.Mission.StepNeeds(i)}
		if r.State.Ticket != nil {
			row.TicketURL = r.State.Ticket.URL
		}
		if mission.Ready(r.Mission, r.State, st.ID) {
			row.State = StateReady
		} else if ss.Status == mission.StepPending {
			row.WaitingOn = r.Mission.Unmet(r.State, st.ID)
		}
		if r.State.Status == ledger.ClosedStatus && ss.Status != mission.StepPassed {
			row.State = string(ledger.ClosedStatus)
		}
		if a, e := mission.FindAttempt(&r.State, ss.Attempt); e == nil {
			v, _ := s.Claims.ClaimOf(*a)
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

func waitingReview(r mission.Record, step string) string {
	if r.State.Status == ledger.ClosedStatus {
		return ""
	}
	for _, cp := range r.Mission.Checkpoints {
		if r.State.Checkpoints[cp.ID].Status != mission.CheckpointPending {
			continue
		}
		if cp.After == step {
			return cp.ID
		}
		if !r.State.Passed(step) && slices.Contains(r.Mission.Unmet(r.State, step), cp.After) {
			return cp.ID
		}
	}
	return ""
}

func stepNext(r mission.Record, row StepRow) *string {
	if id := waitingReview(r, row.Step); id != "" {
		line := mission.AcceptCommand(r.Handle, id, "")
		return &line
	}
	ref := r.Handle + " " + row.Step
	line := ""
	running := row.State == string(mission.StepRunning)
	switch {
	case row.State == string(ledger.ClosedStatus):
	case running && row.Claim != claims.ClaimLive && strings.Contains(row.Checks, ": "+string(mission.VerdictFailed)):
		line = "mission complete " + ref + " --brief FILE"
	case running && row.Claim == claims.ClaimLive:
		line = "mission open " + ref
	case running && row.Claim == claims.ClaimUnknown:
		line = "mission claim " + ref + " --take"
	case running:
		line = "mission claim " + ref
	case row.State == StateReady:
		line = "mission claim " + ref
		if a, e := mission.FindAttempt(&r.State, row.Run); e == nil && a.Status == mission.AttemptFailed && a.Sortie == r.State.Sortie {
			line = "mission retry " + ref + " --note TEXT"
		}
	case row.State == string(mission.StepFailed) && r.State.Status == mission.StatusFailed:
		line = "mission reopen " + r.Handle
	}
	if line == "" {
		return nil
	}
	return &line
}

func (s *Views) BoardRecord(scope, run string) (any, error) {
	if !strings.Contains(scope, "/") {
		return s.ListViews()
	}
	r, e := s.Ledger.Load(scope)
	if e != nil {
		return nil, e
	}
	out := claims.ContextOf(r, run)
	out.PendingAsks = s.Asks.Count(r)
	return out, nil
}
