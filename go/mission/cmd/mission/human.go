package main

import (
	"encoding/json"
	"fmt"
	"strings"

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
	case []stepRow:
		out := make([]string, 0, len(x))
		for _, r := range x {
			out = append(out, rowLine(r))
		}
		if len(out) == 0 {
			out = append(out, "no steps")
		}
		return out
	case completion:
		line := fmt.Sprintf("%s %s %s (run %s)", x.Handle, x.Step, x.Status, x.Attempt)
		if x.Checks != "" {
			line += " · " + x.Checks
		}
		return []string{withNext(line, x.NextCommand)}
	case mission.Claim:
		return []string{fmt.Sprintf("%s %s claimed by %s (run %s); brief %s; finish with: mission complete %s %s", x.Handle, x.Step.ID, x.Attempt.Agent, x.Attempt.ID, x.Environment["MISSION_BRIEF"], x.Handle, x.Step.ID)}
	case openView:
		line := fmt.Sprintf("%s %s run %s on %s: %s", x.Handle, x.Step, x.Run, x.Machine, x.Action)
		if x.Window != "" {
			line += " window " + x.Window
		}
		if x.Command != "" {
			line += " → " + x.Command
		}
		return []string{line}
	case closedView:
		if x.Already {
			return []string{x.Handle + " already " + x.Status}
		}
		return []string{x.Handle + " " + x.Status + platformSuffix(x.CloseNote)}
	case mission.Record:
		return []string{recordLine(viewOf(x))}
	case recordView:
		return []string{recordLine(x)}
	case contextView:
		return []string{recordLine(x.recordView)}
	case decisionView:
		return []string{recordLine(x.recordView)}
	case []recordView:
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
	case missionListView:
		out := []string{}
		for _, r := range x {
			out = append(out, missionLine(r))
		}
		return out
	}
	b, _ := json.Marshal(v)
	return []string{string(b)}
}

func rowLine(r stepRow) string {
	parts := []string{r.Handle, r.Step, r.State}
	if r.Claim != "" && r.Claim != claimReleased {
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

func recordLine(v recordView) string {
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
