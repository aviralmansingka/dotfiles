package board

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/bus"
	ui "mission.local/prototype/internal/ui/holotable"
)

func stepDetail(r mission.Record, st mission.Step) *ui.BoardDetail {
	d := &ui.BoardDetail{Instructions: st.Instructions, Acceptance: st.Acceptance,
		Retries: max(0, r.State.Steps[st.ID].Attempts-1), RetryLimit: r.Mission.AttemptBudget(st.ID) - 1}
	if ticket := r.State.Ticket; ticket != nil {
		d.Ticket = cmp.Or(ticket.URL, ticket.ID)
	}
	for _, check := range mission.StepChecks(st) {
		if name, advisory := mission.Advisory(check); advisory {
			d.Advisory = append(d.Advisory, name)
		} else {
			d.Required = append(d.Required, check)
		}
	}
	for _, cp := range r.Mission.Checkpoints {
		if cp.After != st.ID {
			continue
		}
		c := ui.BoardCheckpoint{ID: cp.ID, Question: cp.Question}
		state := r.State.Checkpoints[cp.ID]
		if state.Actor != "" || state.Note != "" {
			c.Decision = decisionText(state.Status, state.Actor, state.Note)
		}
		for _, decision := range slices.Backward(r.State.Decisions) {
			if decision.Checkpoint != cp.ID || state.Attempt != "" && state.Attempt != decision.Attempt ||
				state.Hash != "" && state.Hash != decision.EvidenceHash {
				continue
			}
			c.Decision = decisionText(decision.Decision, decision.Actor, decision.Note)
			break
		}
		d.Checkpoints = append(d.Checkpoints, c)
	}
	return d
}

func decisionText(action, actor, note string) string {
	text := strings.TrimSpace(action + " " + actor)
	if note != "" {
		text += ": " + note
	}
	return text
}

func (s *Source) localFile(handle, rel string) string {
	if !filepath.IsLocal(rel) {
		return ""
	}
	path, err := s.Vault.Path(handle, rel)
	if err != nil {
		return ""
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}

func (s *Source) runDetail(handle string, a mission.Attempt) ui.BoardRun {
	var labels mission.Labels
	if a.Definition != nil {
		labels = a.Definition.Labels
	}
	run := ui.BoardRun{ID: a.ID, Actor: a.Agent, Role: actorRole(a.Agent, labels["role"]),
		Harness: cmp.Or(a.Harness, labels["harness"]), Model: cmp.Or(a.Model, labels["model"]),
		Machine: a.Machine, Started: a.Started, Ended: a.Ended, Outcome: a.Status}
	for _, e := range slices.Backward(a.Events) {
		if run.Model != "" {
			break
		}
		run.Model = e.Model
	}
	if a.Briefing {
		b, err := platform.BoundedFile(s.localFile(handle, a.Artifact), 16<<20)
		if err == nil && (a.ArtifactHash == "" || a.ArtifactHash == mission.Digest(b)) {
			run.Briefing = string(b)
		}
	}
	for _, verification := range a.Verifications {
		for _, result := range verification.Results {
			check := ui.BoardCheck{Name: result.Check, Verdict: result.Verdict, Summary: result.Summary}
			if len(result.Evidence) > 0 {
				check.Log = s.localFile(handle, result.Evidence[0].Path)
			}
			run.Checks = append(run.Checks, check)
		}
	}
	return run
}

func (s *Source) threadDetail(ctx context.Context, row ui.BoardStep) error {
	if row.Thread == 0 || s.Bus == nil {
		return nil
	}
	messages, err := s.Bus.Read(ctx, bus.ReadFilter{Channel: row.Channel, Thread: row.Thread})
	if errors.Is(err, bus.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	d := row.Detail
	for _, msg := range messages {
		if msg.Re != row.Thread || msg.Labels["step"] != "" && msg.Labels["step"] != row.Step {
			continue
		}
		if _, role, _, _ := ui.RoleBadge(msg.Author); msg.Labels["kind"] == "summary" && role == ui.RoleCommander {
			for i, cp := range d.Checkpoints {
				if id := msg.Labels["checkpoint"]; id == "" || id == cp.ID {
					d.Checkpoints[i].Summary = msg.Text
				}
			}
		}
		var paths []string
		for _, key := range slices.Sorted(maps.Keys(msg.Labels)) {
			if strings.HasPrefix(key, "evidence.") && strings.HasSuffix(key, ".path") {
				paths = append(paths, msg.Labels[key])
			}
		}
		if len(paths) > 0 || msg.Labels["mission.event"] == "evidence" || msg.Labels["kind"] == "evidence" {
			d.Evidence = append(d.Evidence, msg.Text)
			d.Evidence = append(d.Evidence, paths...)
		}
	}
	return nil
}
