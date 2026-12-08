package main

import (
	"fmt"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

const recordExecution = "record"

type recordedStep struct {
	Handle        string         `json:"handle"`
	Step          string         `json:"step"`
	Attempt       string         `json:"attempt"`
	Status        string         `json:"status"`
	Checks        string         `json:"checks,omitempty"`
	Already       bool           `json:"already,omitempty"`
	PendingReview *pendingReview `json:"pending_review"`
	NextCommand   *string        `json:"next_command"`
}

func (s *App) record(h, stepID string, refs []string, note, cwd, actor string) (recordedStep, error) {
	out := recordedStep{Handle: h, Step: stepID}
	evidence := []string{}
	for _, ref := range refs {
		if ref = strings.TrimSpace(ref); ref != "" {
			evidence = append(evidence, ref)
		}
	}
	if note = trimNote(note); h == "" || stepID == "" || len(evidence) == 0 || note == "" {
		return out, mission.Problem("usage", "record needs a step, evidence, and a note: mission record REPO/SLUG STEP --evidence REF --note TEXT")
	}
	if actor = strings.TrimSpace(actor); actor == "" {
		actor = defaultActor()
	}
	if actor == "" {
		return out, mission.Problem("actor_required", "record needs --actor NAME; it defaults to git user.name")
	}
	if e := s.rebaseline(h); e != nil {
		return out, e
	}
	_, e := s.update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		i, e := stepIndex(r.Mission, stepID)
		if e != nil {
			return e
		}
		st := r.Mission.Steps[i]
		if ss := r.State.Steps[st.ID]; ss.Status == "passed" {
			out.Attempt, out.Status, out.Already = ss.Attempt, "succeeded", true
			return mission.ErrNoWrite
		}
		if r.State.Active != "" {
			return mission.Problem("busy", "attempt %s is active; release it with:\n  mission abandon %s --attempt %s --owner --note TEXT\nor close it with:\n  mission finish %s --owner", r.State.Active, r.Handle, r.State.Active, r.Handle)
		}
		if e := missingBefore(*r, st.ID); e != nil {
			return e
		}
		if e := s.briefCurrent(*r); e != nil {
			return e
		}
		repo, e := s.Repo.Repo(r.Mission.Repo)
		if e != nil {
			return e
		}
		dir, e := s.checkoutDir(repo, cwd)
		if e != nil {
			return e
		}
		a, e := s.startAttempt(r, st, mission.Attempt{Agent: actor, Execution: recordExecution, Cwd: dir})
		if e != nil {
			return e
		}
		p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
		if e != nil {
			return e
		}
		if e := platform.AtomicWrite(p, []byte(recordArtifact(st, note, actor, evidence))); e != nil {
			return e
		}
		a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "recorded", At: mission.Now(), Tool: "mission", Summary: note + "\nevidence: " + strings.Join(evidence, " ")})
		out.Attempt = a.ID
		return nil
	})
	if e != nil || out.Already {
		return out, e
	}
	r, e := s.finish(h, out.Attempt, ownerKey, false, note, false, 0)
	if e != nil {
		r, _ = s.finish(h, out.Attempt, ownerKey, true, "Completion rejected: "+e.Error(), false, 0)
	}
	if a, fe := mission.FindAttempt(&r.State, out.Attempt); fe == nil {
		out.Status = a.Status
		if len(a.Verifications) > 0 {
			out.Checks = mission.VerificationSummary(a.Verifications[len(a.Verifications)-1])
		}
	}
	out.PendingReview, out.NextCommand = reviewOf(r), nextCommand(r)
	return out, e
}

func missingBefore(r mission.Record, id string) error {
	missing := []string{}
	for _, st := range r.Mission.Steps {
		if st.ID == id {
			break
		}
		if r.State.Steps[st.ID].Status != "passed" {
			missing = append(missing, st.ID)
		}
		for _, cp := range r.Mission.Checkpoints {
			if cp.After == st.ID && r.State.Checkpoints[cp.ID].Status != "accepted" {
				missing = append(missing, cp.ID)
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	next := fmt.Sprintf("mission record %s %s --evidence REF --note TEXT", r.Handle, missing[0])
	if strings.HasPrefix(missing[0], "C") {
		next = decisionLine(r.Handle, missing[0], "accept", "")
	}
	return mission.Problem("step_blocked", "%s waits on %s; record the earlier steps and accept their reviews first:\n  %s", id, strings.Join(missing, ", "), next)
}

func recordArtifact(st mission.Step, note, actor string, evidence []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s %s\n\nRecorded by %s at %s.\n\n%s\n\n## Evidence\n\n", st.ID, st.Title, actor, mission.Now(), note)
	for _, ref := range evidence {
		fmt.Fprintf(&b, "- %s\n", ref)
	}
	return b.String()
}

func cmdRecord(a platform.Args, s *App) (any, error) {
	if e := ownerShell(); e != nil {
		return nil, e
	}
	return s.record(a.At(1), a.At(2), a.Flags["evidence"], a.Get("note"), a.Get("cwd"), a.Get("actor"))
}
