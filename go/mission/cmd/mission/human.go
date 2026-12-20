package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func humanLines(v any, e error) []string {
	if e != nil {
		code := "error"
		if d, ok := e.(*mission.DomainError); ok {
			code = d.Code
		}
		return []string{code + ": " + e.Error()}
	}
	switch x := v.(type) {
	case []missions.StepRow:
		out := make([]string, 0, len(x))
		for _, r := range x {
			out = append(out, rowLine(r))
		}
		if len(out) == 0 {
			out = append(out, "no steps")
		}
		return out
	case missions.Completion:
		line := fmt.Sprintf("%s %s %s (run %s)", x.Handle, x.Step, x.Status, x.Attempt)
		if x.Checks != "" {
			line += " · " + x.Checks
		}
		return []string{withNext(line, x.NextCommand)}
	case mission.Claim:
		return []string{fmt.Sprintf("%s %s claimed by %s (run %s); brief %s; finish with: mission complete %s %s", x.Handle, x.Step.ID, x.Attempt.Agent, x.Attempt.ID, x.Environment["MISSION_BRIEF"], x.Handle, x.Step.ID)}
	case missions.OpenView:
		line := fmt.Sprintf("%s %s run %s on %s: %s", x.Handle, x.Step, x.Run, x.Machine, x.Action)
		if x.Window != "" {
			line += " window " + x.Window
		}
		if x.Command != "" {
			line += " → " + x.Command
		}
		return []string{line}
	case missions.ClosedView:
		if x.Already {
			return []string{x.Handle + " already " + x.Status}
		}
		return []string{x.Handle + " " + x.Status + platformSuffix(x.CloseNote)}
	case mission.Record:
		return []string{recordLine(missions.View(x))}
	case missions.RecordView:
		return []string{recordLine(x)}
	case missions.ContextView:
		return []string{recordLine(x.RecordView)}
	case missions.DecisionView:
		return []string{recordLine(x.RecordView)}
	case []missions.RecordView:
		out := []string{}
		for _, r := range x {
			out = append(out, recordLine(r))
		}
		return out
	case busResponse:
		if messages, ok := x["messages"].([]bus.Message); ok {
			out := []string{}
			for _, m := range messages {
				out = append(out, strings.TrimSuffix(bus.MessageLine(m), "\n"))
			}
			if next, ok := x["next"].(string); ok {
				out = append(out, "→ "+next)
			}
			return out
		}
	case missions.MissionList:
		out := []string{}
		for _, r := range x {
			out = append(out, missionLine(r))
		}
		return out
	}
	b, _ := json.Marshal(v)
	return []string{string(b)}
}

func rowLine(r missions.StepRow) string {
	parts := []string{r.Handle, r.Step, r.State}
	if r.Claim != "" && r.Claim != missions.ClaimReleased {
		claim := "claim " + r.Claim
		if r.ClaimSince != "" {
			claim += " for " + r.ClaimSince
		}
		holder := r.Holder
		if r.Harness != "" {
			holder += " via " + r.Harness
		}
		parts = append(parts, claim, holder+" on "+r.Machine)
	}
	if r.Checks != "" {
		parts = append(parts, r.Checks)
	}
	if r.Review != "" {
		parts = append(parts, "review "+r.Review)
	}
	if r.TicketURL != "" {
		parts = append(parts, r.TicketURL)
	}
	return withNext(strings.Join(parts, " · ")+" — "+r.Title, r.NextCommand)
}

func recordLine(v missions.RecordView) string {
	line := fmt.Sprintf("%s %s", v.Handle, v.State.Status)
	if v.State.Ticket != nil {
		line += " · " + v.State.Ticket.URL
	}
	if v.State.Current != "" {
		line += " at " + v.State.Current
	}
	return withNext(line+" — "+v.Mission.Title, v.NextCommand)
}

func withNext(line string, next *string) string {
	if next == nil {
		return line
	}
	return line + " → " + *next
}

func platformSuffix(note string) string {
	if note == "" {
		return ""
	}
	return ": " + note
}

func missionLine(r missions.RecordView) string {
	captain := "-"
	for _, sortie := range r.State.Sorties {
		if sortie.Number == r.State.Sortie && sortie.Captain != "" {
			captain = sortie.Captain
		}
	}
	step := r.State.Current
	if step == "" || r.State.Status == mission.StatusReady {
		if next, e := mission.NextStep(r.Mission, r.State); e == nil {
			step = next.ID
		}
	}
	attempts, budget := 0, 3
	if step != "" {
		attempts = r.State.Steps[step].Attempts
		budget = r.Mission.AttemptBudget(step)
	} else {
		step = "-"
	}
	var needs []string
	if !missions.Finished(r.State.Status) {
		needs = missions.PendingReviews(r.Record)
		if r.State.Question != "" {
			needs = append(needs, "question: "+strings.Join(strings.Fields(r.State.Question), " "))
		} else if r.PendingAsks > 0 {
			needs = append(needs, "question")
		}
	} else if r.State.Status == mission.StatusFailed {
		needs = []string{"failed"}
	}
	line := fmt.Sprintf("%s %s · sortie %d/%d · captain %s · %s attempt %d/%d", r.Handle, r.State.Status, r.State.Sortie, r.Mission.SortieBudget(), captain, step, attempts, budget)
	if len(needs) > 0 {
		line += " · needs " + strings.Join(needs, ", ")
	}
	return line
}
