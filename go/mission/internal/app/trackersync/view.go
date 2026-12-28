package trackersync

import (
	"cmp"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/specmd"
)

func View(r mission.Record, brief func(mission.Attempt) string) missions.View {
	m, s := r.Mission, r.State
	var v missions.View
	top := missions.ItemView{Key: "", State: string(s.Status)}
	switch s.Status {
	case mission.StatusSucceeded:
		top.Closed, top.Reason = true, missions.Completed
	case mission.StatusCanceled, mission.StatusFailed:
		top.Closed, top.Reason = true, missions.NotPlanned
	}
	v.Items = append(v.Items, top)
	whole := specmd.Whole(m)
	for _, st := range m.Steps {
		if whole {
			break
		}
		ss := s.Steps[st.ID]
		item := missions.ItemView{Key: st.ID, State: string(cmp.Or(ss.Status, mission.StepPending))}
		if ss.Status == mission.StepPassed {
			item.Closed, item.Reason = true, missions.Completed
		}
		v.Items = append(v.Items, item)
		for _, cp := range m.Checkpoints {
			if cp.After != st.ID {
				continue
			}
			cs := s.Checkpoints[cp.ID]
			ci := missions.ItemView{Key: cp.ID, State: string(cmp.Or(cs.Status, mission.CheckpointNotReached))}
			switch cs.Status {
			case mission.CheckpointAccepted:
				ci.Closed, ci.Reason = true, missions.Completed
			case mission.CheckpointPending:
				ci.Assign = true
			}
			v.Items = append(v.Items, ci)
		}
	}
	v.Notes = append(v.Notes, missions.Note{Item: "", Key: "status", Body: status(r)})
	for _, a := range s.Attempts {
		if _, err := m.StepIndex(a.Step); err != nil {
			continue
		}
		body := attempt(r, a)
		if brief != nil {
			if text := strings.TrimSpace(brief(a)); text != "" {
				body += "\n\n<details><summary>Briefing</summary>\n\n" + text + "\n\n</details>"
			}
		}
		on := a.Step
		if whole {
			on = ""
		}
		v.Notes = append(v.Notes, missions.Note{Item: on, Key: "attempt " + a.ID, Body: body})
	}
	for i, d := range s.Decisions {
		if !hasCheckpoint(m, d.Checkpoint) {
			continue
		}
		v.Notes = append(v.Notes, missions.Note{Item: d.Checkpoint, Key: "decision " + strconv.Itoa(i+1), Body: decision(d)})
	}
	return v
}

func hasCheckpoint(m mission.Mission, id string) bool {
	for _, cp := range m.Checkpoints {
		if cp.ID == id {
			return true
		}
	}
	return false
}

func status(r mission.Record) string {
	m, s := r.Mission, r.State
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**", s.Status)
	if n := len(s.Sorties); n > 0 {
		so := s.Sorties[n-1]
		fmt.Fprintf(&b, " · sortie %d", so.Number)
		if so.Captain != "" {
			fmt.Fprintf(&b, " · captain `%s`", so.Captain)
		}
		if so.Branch != "" {
			fmt.Fprintf(&b, " · branch `%s`", so.Branch)
		}
	}
	if n := len(s.Orders); n > 0 {
		o := s.Orders[n-1]
		fmt.Fprintf(&b, "\n\nLast word: %s, by %s", strings.TrimSpace(o.Action+" "+o.Target), o.Voice())
		if o.Note != "" {
			fmt.Fprintf(&b, `: "%s"`, oneLine(o.Note))
		}
	}
	if s.Question != "" {
		fmt.Fprintf(&b, "\n\n> %s", oneLine(s.Question))
	}
	b.WriteString("\n\n| | Step | State | Attempts |\n|---|---|---|---|\n")
	for _, st := range m.Steps {
		ss := s.Steps[st.ID]
		state := string(cmp.Or(ss.Status, mission.StepPending))
		if ss.Status == mission.StepRunning && s.Claim(st.ID) != nil {
			state += " (" + ss.Attempt + ")"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %d of %d |\n", st.ID, cell(st.Title), state, ss.Attempts, m.AttemptBudget(st.ID))
		for _, cp := range m.Checkpoints {
			if cp.After != st.ID {
				continue
			}
			cs := s.Checkpoints[cp.ID]
			state := string(cmp.Or(cs.Status, mission.CheckpointNotReached))
			if cs.Actor != "" && cs.Status == mission.CheckpointAccepted {
				state = "accepted by " + cs.Actor
				if cs.Note != "" {
					state += `: "` + cell(cs.Note) + `"`
				}
			}
			fmt.Fprintf(&b, "| %s | %s | %s | |\n", cp.ID, cell(cp.Question), state)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func attempt(r mission.Record, a mission.Attempt) string {
	st := r.AttemptDefinition(a)
	var b strings.Builder
	fmt.Fprintf(&b, "**%s** · %s · `%s`", a.ID, a.Status, a.Agent)
	harness, model := cmp.Or(a.Harness, st.Labels["harness"], "pi"), cmp.Or(a.Model, st.Labels["model"])
	b.WriteString(" · " + harness)
	if model != "" {
		b.WriteString(" `" + model + "`")
	}
	if a.Machine != "" {
		b.WriteString(" · " + a.Machine)
	}
	if span := times(a); span != "" {
		b.WriteString("\n" + span)
	}
	if n := len(a.Progress); n > 0 {
		p := a.Progress[n-1]
		fmt.Fprintf(&b, "\n\n> %s", oneLine(p.Summary))
		if p.Blocker != "" {
			fmt.Fprintf(&b, "\n\nBlocked: %s", oneLine(p.Blocker))
		}
	} else if n := len(a.Events); n > 0 && a.Events[n-1].Summary != "" {
		fmt.Fprintf(&b, "\n\n> %s", oneLine(a.Events[n-1].Summary))
	}
	if n := len(a.Verifications); n > 0 {
		var checks []string
		for _, c := range a.Verifications[n-1].Results {
			checks = append(checks, fmt.Sprintf("`%s` %s", c.Check, c.Verdict))
		}
		if len(checks) > 0 {
			b.WriteString("\n\nChecks: " + strings.Join(checks, " · "))
		}
	}
	var evidence []string
	if a.ArtifactHash != "" {
		evidence = append(evidence, ref(mission.Evidence{Path: a.Artifact, Hash: a.ArtifactHash}))
	}
	for _, e := range a.Evidence {
		evidence = append(evidence, ref(e))
	}
	if len(evidence) > 0 {
		b.WriteString("\n\nEvidence: " + strings.Join(evidence, " · "))
	}
	return b.String()
}

func times(a mission.Attempt) string {
	start, err := time.Parse(time.RFC3339Nano, a.Started)
	if err != nil {
		return ""
	}
	out := start.UTC().Format("2006-01-02 15:04")
	if end, err := time.Parse(time.RFC3339Nano, a.Ended); err == nil {
		out += " → " + end.UTC().Format("15:04")
	}
	return out + " UTC"
}

func decision(d mission.Decision) string {
	out := fmt.Sprintf("**%s** · %s", d.Decision, d.Actor)
	if d.Note != "" {
		out += ` · "` + oneLine(d.Note) + `"`
	}
	if d.Attempt != "" {
		out += " · covers " + d.Attempt
	}
	return out
}

func ref(e mission.Evidence) string {
	hash := strings.TrimPrefix(e.Hash, "sha256:")
	if len(hash) > 12 {
		hash = hash[:12]
	}
	return "`" + path.Base(e.Path) + "` (" + hash + ")"
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func cell(s string) string { return strings.ReplaceAll(oneLine(s), "|", `\|`) }
