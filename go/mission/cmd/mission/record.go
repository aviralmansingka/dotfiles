package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

const recordExecution = "record"

type completion struct {
	Handle        string         `json:"handle"`
	Step          string         `json:"step"`
	Attempt       string         `json:"run"`
	Status        string         `json:"status"`
	Checks        string         `json:"checks,omitempty"`
	Already       bool           `json:"already,omitempty"`
	PendingReview *pendingReview `json:"pending_review"`
	NextCommand   *string        `json:"next_command"`
}

type completeReq struct {
	Run, Note, Actor, Cwd string
	Evidence              []string
}

func (s *App) complete(h, stepID string, req completeReq) (completion, error) {
	out := completion{Handle: h, Step: stepID}
	evidence := []string{}
	for _, ref := range req.Evidence {
		if ref = strings.TrimSpace(ref); ref != "" {
			evidence = append(evidence, ref)
		}
	}
	note := trimNote(req.Note)
	if e := s.rebaseline(h); e != nil {
		return out, e
	}
	r, e := s.update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		if stepID == "" && r.State.Active == "" && req.Run == "" {
			return mission.Problem("usage", "name the step to complete: mission complete %s STEP --evidence REF", r.Handle)
		}
		if stepID != "" {
			if _, e := stepIndex(r.Mission, stepID); e != nil {
				return e
			}
			if ss := r.State.Steps[stepID]; ss.Status == "passed" {
				out.Attempt, out.Status, out.Already = ss.Attempt, "succeeded", true
				return mission.ErrNoWrite
			}
		}
		var a *mission.Attempt
		if req.Run != "" || r.State.Active != "" {
			held, e := heldRun(r, stepID, req.Run)
			if e != nil {
				return e
			}
			a = held
			if req.Cwd != "" {
				dir, e := filepath.Abs(req.Cwd)
				if e == nil {
					_, e = os.Stat(dir)
				}
				if e != nil {
					return mission.Problem("missing_checkout", "--cwd %s does not exist on this host", req.Cwd)
				}
				a.Cwd = dir
			}
			if e := requireCommitted(*r, a.Cwd); e != nil {
				return e
			}
		} else {
			if len(evidence) == 0 {
				return mission.Problem("usage", "completing an unclaimed step needs evidence: mission complete %s %s --evidence REF", r.Handle, stepID)
			}
			actor := platform.Fallback(strings.TrimSpace(req.Actor), defaultActor())
			if actor == "" {
				return mission.Problem("actor_required", "complete needs --actor NAME; it defaults to git user.name")
			}
			i, _ := stepIndex(r.Mission, stepID)
			st := r.Mission.Steps[i]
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
			dir, e := s.checkoutDir(repo, req.Cwd)
			if e != nil {
				return e
			}
			if e := requireCommitted(*r, dir); e != nil {
				return e
			}
			if a, e = s.startAttempt(r, st, mission.Attempt{Agent: actor, Execution: recordExecution, Cwd: dir}); e != nil {
				return e
			}
			p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
			if e != nil {
				return e
			}
			if e := platform.AtomicWrite(p, []byte(recordArtifact(st, note, actor))); e != nil {
				return e
			}
		}
		out.Step, out.Attempt = a.Step, a.ID
		if len(evidence) == 0 && note == "" {
			if req.Cwd == "" {
				return mission.ErrNoWrite
			}
			return nil
		}
		if e := s.addEvidence(*r, *a, evidence); e != nil {
			return e
		}
		a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "evidence", At: mission.Now(), Tool: "mission", Summary: strings.TrimSpace(note + "\nevidence: " + strings.Join(evidence, " "))})
		return nil
	})
	if e != nil || out.Already {
		return out, e
	}
	r, e = s.finish(h, out.Attempt, false, platform.Fallback(note, "completed"))
	if a, fe := mission.FindAttempt(&r.State, out.Attempt); fe == nil {
		out.Status = a.Status
		if len(a.Verifications) > 0 {
			out.Checks = mission.VerificationSummary(a.Verifications[len(a.Verifications)-1])
		}
	}
	out.PendingReview, out.NextCommand = reviewOf(r), nextCommand(r)
	return out, e
}

func (s *App) addEvidence(r mission.Record, a mission.Attempt, refs []string) error {
	if len(refs) == 0 {
		return nil
	}
	p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
	if e != nil {
		return e
	}
	b, e := os.ReadFile(p)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	text := string(b)
	if !strings.Contains(text, "## Evidence\n") {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		if text != "" {
			text += "\n"
		}
		text += "## Evidence\n\n"
	}
	for _, ref := range refs {
		if !strings.Contains(text, "- "+ref+"\n") {
			text += "- " + ref + "\n"
		}
	}
	if e := os.MkdirAll(filepath.Dir(p), 0o700); e != nil {
		return e
	}
	return platform.AtomicWrite(p, []byte(text))
}

// requireCommitted refuses to complete an implementation step while its
// checkout has uncommitted changes: the checks would pass on work that no
// commit holds, and the branch would not carry the step. A cwd that is not a
// git checkout has nothing to commit.
func requireCommitted(r mission.Record, cwd string) error {
	if r.Mission.Kind != "implementation" || cwd == "" {
		return nil
	}
	out, e := exec.Command("git", "-C", cwd, "status", "--porcelain").Output()
	if e != nil || len(bytes.TrimSpace(out)) == 0 {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) > 10 {
		lines = append(lines[:10], fmt.Sprintf("… and %d more", len(lines)-10))
	}
	return mission.Problem("uncommitted_changes", "%s has uncommitted changes; commit them on the mission branch, then complete again:\n%s", cwd, strings.Join(lines, "\n"))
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
	next := fmt.Sprintf("mission complete %s %s --evidence REF", r.Handle, missing[0])
	if strings.HasPrefix(missing[0], "C") {
		next = decisionLine(r.Handle, missing[0], "accept", "")
	}
	return mission.Problem("step_blocked", "%s waits on %s; record the earlier steps and accept their reviews first:\n  %s", id, strings.Join(missing, ", "), next)
}

func recordArtifact(st mission.Step, note, actor string) string {
	return strings.TrimSpace(fmt.Sprintf("# %s %s\n\nCompleted by %s at %s.\n\n%s", st.ID, st.Title, actor, mission.Now(), note)) + "\n"
}
