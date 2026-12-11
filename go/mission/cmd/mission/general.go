package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func authorize(cmd string, a platform.Args) error {
	profile := busProfile(a)
	role, e := mission.RoleOf(profile)
	if e != nil {
		return e
	}
	if isBusCommand(cmd) {
		return nil
	}
	action := mission.Action(cmd)
	switch cmd {
	case "run", "attach", "workspace", "release", "heartbeat":
		action = "claim"
	case "verify":
		action = "complete"
	case "progress", "hook", "reply":
		action = "post"
	case "ask":
		if profile == "commander" {
			return nil
		}
		if !a.Has("list") {
			action = "post"
		}
	}
	if _, ok := mission.Permissions[action]; !ok {
		return nil
	}
	if e := mission.Allow(profile, action); e != nil {
		return mission.Problem("forbidden", "%s may not %s %s; only the %s may", role, cmd, a.At(1), mission.Who(action))
	}
	return nil
}

func finished(status string) bool {
	return status == mission.StatusSucceeded || status == mission.StatusFailed || status == mission.StatusCanceled
}

type missionListView []recordView

func (s *App) missionList() (missionListView, error) {
	records, e := s.listViews()
	if e != nil {
		return nil, e
	}
	out := missionListView{}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, r := range records {
		if finished(r.State.Status) && missionEnd(r.State).Before(cutoff) {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return !finished(out[i].State.Status) && finished(out[j].State.Status) })
	return out, nil
}

func missionEnd(s mission.State) time.Time {
	if at, e := time.Parse(time.RFC3339Nano, s.ClosedAt); e == nil {
		return at
	}
	if n := len(s.Sorties); n > 0 && s.Sorties[n-1].Outcome == s.Status {
		if at, e := time.Parse(time.RFC3339Nano, s.Sorties[n-1].Ended); e == nil {
			return at
		}
	}
	var end time.Time
	for _, a := range s.Attempts {
		if at, e := time.Parse(time.RFC3339Nano, a.Ended); e == nil && at.After(end) {
			end = at
		}
	}
	return end
}

func missionLine(r recordView) string {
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
	if !finished(r.State.Status) {
		needs = pendingReviewIDs(r.Record)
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

func cmdAccept(a platform.Args, s *App) (any, error) {
	if a.At(1) == "" || len(a.Pos) > 3 {
		return nil, mission.Problem("usage", "accept needs a mission: mission accept REPO/SLUG [C02] --note TEXT")
	}
	actor, e := busActor(busProfile(a))
	if e != nil {
		return nil, e
	}
	out, e := s.decide(decisionRequest{Handle: a.At(1), ID: a.At(2), Decision: "accept", Note: a.Get("note"), Actor: actor})
	if e != nil {
		return nil, e
	}
	return decisionView{recordView: viewOf(out.Record), AlreadyDecided: out.Already}, nil
}
