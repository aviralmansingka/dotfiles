package board

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/adapters/claims"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	ui "mission.local/prototype/internal/ui/holotable"
)

func (s *Source) List(ctx context.Context, filter ui.BoardFilter) ([]ui.BoardStep, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	records, err := s.Tracker.List()
	if err != nil {
		return nil, err
	}
	now := s.Now()
	var rows []ui.BoardStep
	for _, r := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch r.State.Status {
		case mission.StatusReady, mission.StatusRunning, mission.StatusWaiting, mission.StatusStopped, mission.StatusRetrying, mission.StatusFailed, mission.StatusCanceled, mission.StatusSucceeded:
		default:
			continue
		}
		local, err := s.local(r)
		if err != nil {
			return nil, err
		}
		current := firstOpen(r)
		for i := range r.Mission.Steps {
			row, err := s.row(ctx, r, local, i, current, now)
			if err != nil {
				return nil, err
			}
			if row.State == ui.BoardCompleted || r.State.Status == mission.StatusFailed || r.State.Status == mission.StatusCanceled || r.State.Status == mission.StatusSucceeded {
				if row.FinishedAt.IsZero() || row.State != ui.BoardCompleted && row.State != ui.BoardFailed {
					continue
				}
				row.ExpiresAt = row.FinishedAt.Add(24 * time.Hour)
			}
			if filter.Matches(row, now) {
				rows = append(rows, row)
			}
		}
	}
	slices.SortFunc(rows, ui.ByWritten)
	return rows, nil
}

func (s *Source) local(r mission.Record) (mission.State, error) {
	if s.Tracker == s.Vault {
		return r.State, nil
	}
	local, err := s.Vault.Read(r.Handle)
	var problem *mission.DomainError
	if errors.As(err, &problem) && problem.Code == "not_found" {
		return mission.State{}, nil
	}
	return local.State, err
}

func firstOpen(r mission.Record) string {
	for _, st := range r.Mission.Steps {
		if !mission.Merged(r.Mission, r.State, st.ID) {
			return st.ID
		}
	}
	return ""
}

func stamp(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func actorRole(actor, fallback string) string {
	profile := actor[strings.LastIndexByte(actor, '/')+1:]
	if role, err := mission.RoleOf(profile); profile != "" && err == nil {
		return string(role)
	}
	if _, role, _, _ := ui.RoleBadge("/" + profile); role != ui.RoleUnknown && role != ui.RoleHuman {
		return role.String()
	}
	return fallback
}

func (s *Source) row(ctx context.Context, r mission.Record, local mission.State, i int, current string, now time.Time) (ui.BoardStep, error) {
	m, state := r.Mission, r.State
	st := m.Steps[i]
	ss := state.Steps[st.ID]
	labels := mission.Labels{}
	maps.Copy(labels, m.Labels)
	maps.Copy(labels, st.Labels)
	row := ui.BoardStep{ID: r.Handle + "/" + st.ID, Step: st.ID, Title: st.Title, Channel: "m/" + r.Handle, Labels: labels,
		Owner: labels["owner"], For: labels["for"], Role: cmp.Or(labels["role"], "trooper"), Harness: cmp.Or(labels["harness"], "pi"), Model: labels["model"],
		CreatedAt: stamp(m.Created), Thread: local.Steps[st.ID].ThreadID, State: ui.BoardWaiting}
	if row.For == "" && st.Agent != "any" {
		row.For = st.Agent
	}
	if i > 0 {
		row.Needs = []string{r.Handle + "/" + m.Steps[i-1].ID}
	}
	if n := len(state.Sorties); n > 0 {
		row.Owner = cmp.Or(row.Owner, state.Sorties[n-1].Captain)
	}
	var a mission.Attempt
	if run, err := mission.FindAttempt(&local, local.Steps[st.ID].Attempt); err == nil && run.Step == st.ID {
		a = *run
		row.Actor, row.Machine = a.Agent, a.Machine
		row.Harness, row.Model = cmp.Or(a.Harness, row.Harness), cmp.Or(a.Model, row.Model)
		row.Role = actorRole(a.Agent, row.Role)
		row.StartedAt, row.FinishedAt = stamp(a.Started), stamp(a.Ended)
		var updated time.Time
		if n := len(a.Progress); n > 0 {
			p := a.Progress[n-1]
			row.Update, updated = p.Summary, stamp(p.At)
		}
		for _, ev := range slices.Backward(a.Events) {
			row.Model = cmp.Or(row.Model, ev.Model)
			if ev.Summary != "" && ev.Type != "version" && (row.Update == "" || stamp(ev.At).After(updated)) {
				row.Update, updated = ev.Summary, stamp(ev.At)
			}
			if row.Model != "" && row.Update != "" {
				break
			}
		}
	}
	switch {
	case st.ID == current && state.Status == mission.StatusWaiting:
		row.State = ui.BoardBlocked
		row.Blocked = &ui.BoardHold{Kind: "decision", Reason: state.Question}
		for _, cp := range m.Checkpoints {
			if cp.ID == state.Pending {
				row.Blocked = &ui.BoardHold{Kind: cp.ID, Reason: cp.Question}
			}
		}
		row.Update = cmp.Or(row.Blocked.Reason, row.Update)
	case st.ID == current && state.Status == mission.StatusStopped:
		row.State = ui.BoardStopped
	case st.ID == current && state.Status == mission.StatusRetrying:
		row.State = ui.BoardRetrying
	case ss.Status == "passed" || ss.Status == "canceled" || state.Status == mission.StatusCanceled && (a.Status == mission.StatusCanceled || a.Status == claims.Released):
		row.State, row.Result = ui.BoardCompleted, row.Update
	case ss.Status == "failed" || a.Status == "failed" && a.Sortie == state.Sortie:
		row.State, row.Reason = ui.BoardFailed, row.Update
	case ss.Status == "running":
		row.State = ui.BoardClaimed
		if a.ID == "" || !mission.Active(a) {
			row.Harness, row.Model = "", ""
			break
		}
		beat, _, err := s.Bus.LastBeat(ctx, a.ID)
		if err != nil {
			return row, err
		}
		claim := claims.Of(a, beat, platform.Machine(), now)
		row.Claim = &ui.BoardClaim{Actor: a.Agent, State: claim.State}
		if claim.HeartbeatAt != "" {
			row.Claim.Until = beat.Add(claims.LiveWindow)
		}
		if progress := claims.LastProgress(a); row.Role == "trooper" && !progress.IsZero() {
			quiet := progress.Add(3 * (mission.Mission{Labels: labels}).UpdateEvery())
			if row.Claim.Until.IsZero() || quiet.Before(row.Claim.Until) {
				row.Claim.Until = quiet
			}
		}
	case st.ID == current:
		row.State = ui.BoardReady
	}
	if row.FinishedAt.IsZero() && (row.State == ui.BoardCompleted || row.State == ui.BoardFailed) {
		row.FinishedAt = stamp(state.ClosedAt)
		if n := len(state.Sorties); row.FinishedAt.IsZero() && n > 0 && state.Sorties[n-1].Outcome == state.Status {
			row.FinishedAt = stamp(state.Sorties[n-1].Ended)
		}
	}
	return row, nil
}

func (s *Source) Get(ctx context.Context, id string) (ui.BoardStep, []ui.BoardEvent, error) {
	var row ui.BoardStep
	if err := ctx.Err(); err != nil {
		return row, nil, err
	}
	cut := strings.LastIndexByte(id, '/')
	if cut < 0 {
		return row, nil, mission.Problem("not_found", "no step %s", id)
	}
	r, err := s.Tracker.Read(id[:cut])
	if err != nil {
		return row, nil, err
	}
	step := id[cut+1:]
	i := slices.IndexFunc(r.Mission.Steps, func(st mission.Step) bool { return st.ID == step })
	if i < 0 || r.State.Status == "draft" {
		return row, nil, mission.Problem("not_found", "no step %s", id)
	}
	local, err := s.local(r)
	if err != nil {
		return row, nil, err
	}
	row, err = s.row(ctx, r, local, i, firstOpen(r), s.Now())
	if err != nil {
		return row, nil, err
	}
	row.Detail = stepDetail(r, r.Mission.Steps[i])
	if err := s.threadDetail(ctx, row); err != nil {
		return row, nil, err
	}
	events := []ui.BoardEvent{{Type: "created", At: row.CreatedAt, Needs: row.Needs, For: row.For}}
	for _, a := range local.Attempts {
		if a.Step != step {
			continue
		}
		row.Detail.Runs = append(row.Detail.Runs, s.runDetail(r.Handle, a))
		events = append(events, ui.BoardEvent{Type: "claimed", By: a.Agent, At: stamp(a.Started)})
		for _, e := range a.Events {
			events = append(events, ui.BoardEvent{Type: e.Type, At: stamp(e.At), By: cmp.Or(e.Actor, a.Agent), Note: e.Summary})
		}
		for _, p := range a.Progress {
			events = append(events, ui.BoardEvent{Type: "progress", At: stamp(p.At), By: a.Agent, Note: p.Summary})
		}
	}
	slices.SortStableFunc(events, func(a, b ui.BoardEvent) int { return a.At.Compare(b.At) })
	return row, events, nil
}
