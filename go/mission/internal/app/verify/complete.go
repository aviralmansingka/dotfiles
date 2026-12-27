package verify

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

const recordExecution = "record"

type Completion struct {
	Handle        string                `json:"handle"`
	Step          string                `json:"step"`
	Attempt       string                `json:"run"`
	Status        mission.AttemptStatus `json:"status"`
	Checks        string                `json:"checks,omitempty"`
	Already       bool                  `json:"already,omitempty"`
	PendingReview *ledger.PendingReview `json:"pending_review"`
	NextCommand   *string               `json:"next_command"`
	PullRequest   *mission.PullRequest  `json:"pull_request,omitempty"`
}

type CompleteReq struct {
	Run, Note, Actor, Cwd string
	Evidence              []string
	Briefing              *ledger.Briefing
}

func (s *Verifier) Complete(h, stepID string, req CompleteReq) (Completion, error) {
	out := Completion{Handle: h, Step: stepID}
	evidence := []string{}
	for _, ref := range req.Evidence {
		if ref = strings.TrimSpace(ref); ref != "" {
			evidence = append(evidence, ref)
		}
	}
	note := ledger.TrimNote(req.Note)
	prep := s.preparing()
	if e := prep.Ledger.Rebaseline(h); e != nil {
		return out, e
	}
	if req.Briefing != nil && req.Run == "" && req.Cwd == "" && stepID != "" {
		if e := prep.Worktree.PrepareCompletion(h, stepID); e != nil {
			return out, e
		}
	}
	r, e := prep.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		if e := r.RequireResumed(); e != nil {
			return e
		}
		if stepID == "" && len(r.State.Held()) == 0 && req.Run == "" {
			return mission.Problem("usage", "name the step to complete: mission complete %s STEP --brief FILE", r.Handle)
		}
		if stepID != "" {
			if _, e := r.Mission.StepIndex(stepID); e != nil {
				return e
			}
			if r.State.Passed(stepID) {
				out = Completion{Handle: h, Step: stepID, Attempt: r.State.Steps[stepID].Attempt, Status: mission.AttemptSucceeded, Already: true}
				return mission.ErrNoWrite
			}
		}
		var a *mission.Attempt
		if req.Run != "" || stepID == "" || r.State.Claim(stepID) != nil {
			held, e := r.ClaimedRun(stepID, req.Run)
			if e != nil {
				return e
			}
			if e := r.RequireResumed(); e != nil {
				return e
			}
			a = held
			if req.Cwd != "" {
				dir, e := filepath.EvalSymlinks(req.Cwd)
				if e == nil {
					dir, e = filepath.Abs(dir)
				}
				if e != nil {
					return mission.Problem("missing_checkout", "--cwd %s does not exist on this host", req.Cwd)
				}
				a.MovedTo(dir)
			}
			if claims.ManagedStep(*r, *a) {
				if _, e := s.Worktree.Tip(*r, *a); e != nil {
					return e
				}
			}
			if e := s.Worktree.RequireCommitted(*r, a.Cwd); e != nil {
				return e
			}
		} else {
			if req.Briefing == nil && len(evidence) == 0 {
				return mission.Problem("usage", "completing an unclaimed step needs evidence: mission complete %s %s --brief FILE", r.Handle, stepID)
			}
			if e := claims.Claimable(*r); e != nil {
				return e
			}
			actor := cmp.Or(strings.TrimSpace(req.Actor), ledger.DefaultActor(s.Identity))
			if actor == "" {
				return mission.Problem("actor_required", "complete needs --actor NAME; it defaults to git user.name")
			}
			i, _ := r.Mission.StepIndex(stepID)
			st := r.Mission.Steps[i]
			if e := r.MissingBefore(st.ID); e != nil {
				return e
			}
			if e := claims.BriefCurrent(*r); e != nil {
				return e
			}
			repo, e := s.Repos.Repo(r.Mission.Repo)
			if e != nil {
				return e
			}
			cwd := req.Cwd
			if r.State.Runtime != nil && r.Mission.Kind == "implementation" {
				cwd = cmp.Or(cwd, r.State.Runtime.Cwd)
			}
			dir, e := s.Worktree.CheckoutDir(repo, cwd)
			if e != nil {
				return e
			}
			if e := s.Worktree.RequireCommitted(*r, dir); e != nil {
				return e
			}
			if a, e = s.Claims.StartAttempt(r, st, mission.Attempt{Agent: actor, Execution: recordExecution, Cwd: dir}); e != nil {
				return e
			}
			if req.Briefing == nil {
				p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
				if e != nil {
					return e
				}
				if e := s.Files.Write(p, []byte(recordArtifact(st, note, actor))); e != nil {
					return e
				}
			}
		}
		out.Step, out.Attempt = a.Step, a.ID
		posted, e := postedEvidence(*a)
		if e != nil {
			return e
		}
		refs := append(posted, evidence...)
		if req.Briefing != nil {
			text := req.Briefing.Text
			if len(refs) > 0 {
				text += "\n## Additional evidence\n\n- " + strings.Join(refs, "\n- ") + "\n"
			}
			if e := s.writeBriefing(*r, *a, text); e != nil {
				return e
			}
			a.RecordBriefing()
		} else if len(refs) == 0 && note == "" {
			if req.Cwd == "" {
				return mission.ErrNoWrite
			}
			return nil
		}
		if req.Briefing == nil {
			if e := s.addEvidence(*r, *a, refs); e != nil {
				return e
			}
		}
		if len(evidence) > 0 || note != "" {
			a.RecordEvidence(note, evidence)
		}
		return nil
	})
	if e != nil || out.Already {
		return out, e
	}
	if req.Briefing != nil {
		if a, e := mission.FindAttempt(&r.State, out.Attempt); e != nil {
			return out, e
		} else if _, e = s.Worktree.Sync(r, *a); e != nil {
			return out, e
		}
		if r, e = prep.Verify(h, out.Attempt); e != nil {
			return out, e
		}
	}
	r, e = s.Finish(h, out.Attempt, false, cmp.Or(note, "completed"))
	var status mission.AttemptStatus
	checks := ""
	if a, fe := mission.FindAttempt(&r.State, out.Attempt); fe == nil {
		status = a.Status
		if len(a.Verifications) > 0 {
			checks = mission.VerificationSummary(a.Verifications[len(a.Verifications)-1])
		}
	}
	return Completion{Handle: out.Handle, Step: out.Step, Attempt: out.Attempt, Status: status, Checks: checks, PendingReview: ledger.ReviewOf(r), NextCommand: ledger.NextCommand(r), PullRequest: r.State.PullRequest}, e
}

func (s *Verifier) addEvidence(r mission.Record, a mission.Attempt, refs []string) error {
	if len(refs) == 0 {
		return nil
	}
	p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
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
	return s.Files.Write(p, []byte(text))
}

func recordArtifact(st mission.Step, note, actor string) string {
	return strings.TrimSpace(fmt.Sprintf("# %s %s\n\nCompleted by %s at %s.\n\n%s", st.ID, st.Title, actor, mission.Now(), note)) + "\n"
}
