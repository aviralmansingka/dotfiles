package holotable

import (
	"context"
	"slices"
	"time"

	"mission.local/prototype/internal/app/tasks"
)

type LedgerTasks struct{ Source *tasks.Source }

func (l LedgerTasks) List(ctx context.Context, f TaskFilter) ([]Task, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	all, e := l.Source.List()
	if e != nil {
		return nil, e
	}
	now := time.Now()
	var out []Task
	for _, t := range all {
		if v := fromLedger(t); taskMatches(v, f, now) {
			out = append(out, v)
		}
	}
	slices.SortStableFunc(out, byWritten)
	return out, nil
}

func (l LedgerTasks) Get(ctx context.Context, id string) (Task, []TaskEvent, error) {
	if e := ctx.Err(); e != nil {
		return Task{}, nil, e
	}
	t, evs, e := l.Source.Get(id)
	if e != nil {
		return Task{}, nil, e
	}
	out := make([]TaskEvent, 0, len(evs))
	for _, ev := range evs {
		out = append(out, TaskEvent{Type: ev.Type, By: ev.By, At: ev.At, Needs: ev.Needs, For: ev.For, Kind: ev.Kind, Note: ev.Note, Until: ev.Until})
	}
	return fromLedger(t), out, nil
}

func (l LedgerTasks) Wait(ctx context.Context, after int64) (int64, error) {
	return l.Source.Wait(ctx, after)
}

func fromLedger(t tasks.Task) Task {
	v := Task{
		ID: t.ID, Step: t.Step, Title: t.Title, Channel: t.Channel, Labels: t.Labels,
		State: TaskState(t.State), Owner: t.Owner, By: t.By, For: t.For, Needs: t.Needs,
		Result: t.Result, Reason: t.Reason, CreatedAt: t.CreatedAt, Thread: t.Thread,
		NextCheck: t.NextCheck, Run: t.Run, Checkpoint: t.Checkpoint, Allows: t.Allows,
	}
	if t.Claim != nil {
		v.Claim = &TaskClaim{Actor: t.Claim.Actor, Until: t.Claim.Until}
	}
	if t.Blocked != nil {
		v.Blocked = &TaskHold{Kind: t.Blocked.Kind, Reason: t.Blocked.Reason}
	}
	return v
}
