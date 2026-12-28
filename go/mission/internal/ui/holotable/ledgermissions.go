package holotable

import (
	"context"

	"mission.local/prototype/internal/app/missionboard"
)

type LedgerMissions struct{ Source *missionboard.Source }

func (l LedgerMissions) List(ctx context.Context) ([]MissionCard, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cards, err := l.Source.List()
	if err != nil {
		return nil, err
	}
	out := make([]MissionCard, 0, len(cards))
	for _, c := range cards {
		out = append(out, fromBoard(c))
	}
	return out, nil
}

func (l LedgerMissions) Wait(ctx context.Context, after int64) (int64, error) {
	return l.Source.Wait(ctx, after)
}

func (l LedgerMissions) SetModel(ctx context.Context, handle, step, harness, model string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.Source.SetModel(handle, step, harness, model)
}

func (l LedgerMissions) SetJudgeModel(ctx context.Context, handle, step, model string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.Source.SetJudgeModel(handle, step, model)
}

func (l LedgerMissions) AskEdit(ctx context.Context, handle, text, actor string) error {
	return l.Source.Edits.Ask(ctx, handle, text, actor)
}

func (l LedgerMissions) AcceptEdit(ctx context.Context, handle string, id int64, actor string) error {
	return l.Source.Edits.Accept(ctx, handle, id, actor)
}

func (l LedgerMissions) SendBackEdit(ctx context.Context, handle string, id int64, feedback, actor string) error {
	return l.Source.Edits.SendBack(ctx, handle, id, feedback, actor)
}

func (l LedgerMissions) Brief(ctx context.Context, handle string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return l.Source.Brief(handle)
}

func (l LedgerMissions) Define(ctx context.Context, handle string, base, brief []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.Source.Define(handle, base, brief)
}

func fromBoard(c missionboard.Card) MissionCard {
	v := MissionCard{
		Handle: c.Handle, Repo: c.Repo, Title: c.Title, Goal: c.Goal, Status: c.Status, Lane: MissionLane(c.Lane),
		Ticket: c.Ticket, TicketURL: c.TicketURL, Captain: c.Captain, Revision: c.Revision, Created: c.Created,
		Target: c.Target, Parked: c.Parked, Merging: c.Merging, PullURL: c.PullURL, NextCheck: c.NextCheck, Waiting: c.Waiting, SyncError: c.SyncError, Edits: c.Edits, Allows: c.Allows,
	}
	for _, ch := range c.Conflict {
		v.Conflict = append(v.Conflict, MissionChange(ch))
	}
	for _, s := range c.Steps {
		st := MissionStep{ID: s.ID, Title: s.Title, Needs: s.Needs, Status: s.Status, Harness: s.Harness, Model: s.Model, Running: s.Running, Doing: s.Doing,
			Live: s.Live, Working: s.Working, Frozen: s.Frozen, Judge: s.Judge, Judged: s.Judged, Agent: s.Agent, Budget: s.Budget, Acceptance: s.Acceptance, Retry: s.Retry}
		for _, ch := range s.Checks {
			st.Checks = append(st.Checks, MissionCheck{Name: ch.Name, Verdict: ch.Verdict})
		}
		for _, a := range s.Attempts {
			st.Attempts = append(st.Attempts, MissionAttempt{ID: a.ID, Model: a.Model, Agent: a.Agent, Status: a.Status, Note: a.Note, Started: a.Started, Ended: a.Ended, Active: a.Active})
		}
		v.Steps = append(v.Steps, st)
	}
	for _, g := range c.Gates {
		v.Gates = append(v.Gates, MissionGate{ID: g.ID, After: g.After, Question: g.Question, Status: g.Status})
	}
	return v
}
