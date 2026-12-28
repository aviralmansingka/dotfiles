package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/app/ship"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/app/verify"
	"mission.local/prototype/internal/app/views"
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
	case memoryList:
		return x.lines()
	case bus.Note:
		return []string{noteLine(x)}
	case usageReport:
		return x.lines()
	case []views.StepRow:
		out := make([]string, 0, len(x))
		for _, r := range x {
			out = append(out, rowLine(r))
		}
		if len(out) == 0 {
			out = append(out, "no steps")
		}
		return out
	case verify.Completion:
		line := fmt.Sprintf("%s %s %s (run %s)", x.Handle, x.Step, x.Status, x.Attempt)
		if x.Checks != "" {
			line += " · " + x.Checks
		}
		return []string{withNext(line+pullRequestSuffix(x.PullRequest), x.NextCommand)}
	case ship.View:
		if x.Already {
			return []string{x.Handle + " already has " + x.URL}
		}
		return []string{x.Handle + " now has " + x.URL}
	case mission.Claim:
		return []string{fmt.Sprintf("%s %s claimed by %s (run %s); brief %s; finish with: mission complete %s %s", x.Handle, x.Step.ID, x.Attempt.Agent, x.Attempt.ID, x.Environment["MISSION_BRIEF"], x.Handle, x.Step.ID)}
	case runs.OpenView:
		line := fmt.Sprintf("%s %s run %s on %s: %s", x.Handle, x.Step, x.Run, x.Machine, x.Action)
		if x.Window != "" {
			line += " window " + x.Window
		}
		if x.Command != "" {
			line += " → " + x.Command
		}
		return []string{line}
	case sortie.ClosedView:
		if x.Already {
			return []string{x.Handle + " already " + string(x.Status)}
		}
		return []string{x.Handle + " " + string(x.Status) + platformSuffix(x.CloseNote)}
	case mission.Record:
		return []string{recordLine(ledger.View(x))}
	case ledger.RecordView:
		return []string{recordLine(x)}
	case claims.ContextView:
		return []string{recordLine(x.RecordView)}
	case review.DecisionView:
		return []string{recordLine(x.RecordView)}
	case []ledger.RecordView:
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
	case views.MissionList:
		out := []string{}
		for _, r := range x {
			out = append(out, missionLine(r))
		}
		return out
	}
	b, _ := json.Marshal(v)
	return []string{string(b)}
}

func rowLine(r views.StepRow) string {
	parts := []string{r.Handle, r.Step, r.State}
	if len(r.WaitingOn) > 0 {
		parts = append(parts, "needs "+strings.Join(r.WaitingOn, ", "))
	}
	if r.Claim != "" && r.Claim != claims.ClaimReleased {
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

func recordLine(v ledger.RecordView) string {
	line := fmt.Sprintf("%s %s", v.Handle, v.State.Status)
	if v.State.Ticket != nil {
		line += " · " + v.State.Ticket.URL
	}
	if v.State.Current != "" {
		line += " at " + v.State.Current
	}
	line += pullRequestSuffix(v.State.PullRequest)
	if v.State.Ticket != nil && v.State.Ticket.Conflict != nil {
		line += " · spec conflict: mission tracker keep " + v.Handle + " mission|tracker"
	}
	return withNext(line+" — "+v.Mission.Title, v.NextCommand)
}

func withNext(line string, next *string) string {
	if next == nil {
		return line
	}
	return line + " → " + *next
}

func pullRequestSuffix(pr *mission.PullRequest) string {
	switch {
	case pr == nil:
		return ""
	case pr.URL != "":
		return " · " + pr.URL
	}
	reason, _, _ := strings.Cut(pr.Error, "\n")
	return " · no pull request: " + reason
}

func platformSuffix(note string) string {
	if note == "" {
		return ""
	}
	return ": " + note
}

func missionLine(r ledger.RecordView) string {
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
	if !r.State.Status.Finished() {
		needs = r.State.PendingReviews()
		if r.State.Question != "" {
			needs = append(needs, "question: "+strings.Join(strings.Fields(r.State.Question), " "))
		} else if r.PendingAsks > 0 {
			needs = append(needs, "question")
		}
	} else if r.State.Status == mission.StatusFailed {
		needs = []string{"failed"}
	}
	if r.Shippable() && r.State.PullRequestFailed() {
		needs = append(needs, "pull request: "+mission.PullRequestCommand(r.Handle))
	}
	line := fmt.Sprintf("%s %s", r.Handle, r.State.Status)
	if r.State.Status == mission.StatusParked && r.State.Parked != nil {
		line += " · waits for " + r.State.Parked.Target
	}
	if wait := r.MergeWait(); wait != "" && !r.State.Status.Finished() {
		line += " · " + wait
	}
	line += fmt.Sprintf(" · sortie %d/%d · captain %s · %s attempt %d/%d", r.State.Sortie, r.Mission.SortieBudget(), captain, step, attempts, budget)
	if url := r.State.PullRequestURL(); url != "" {
		line += " · " + url
	}
	if len(needs) > 0 {
		line += " · needs " + strings.Join(needs, ", ")
	}
	return line
}
