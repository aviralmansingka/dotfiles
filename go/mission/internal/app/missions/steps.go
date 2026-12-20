package missions

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/domain/mission"
)

func stepIndex(m mission.Mission, id string) (int, error) {
	for i, s := range m.Steps {
		if s.ID == id {
			return i, nil
		}
	}
	return -1, mission.Problem("not_found", "step %s not found", id)
}

type pendingEdit struct {
	Handle       string          `yaml:"handle"`
	Mission      mission.Mission `yaml:"mission"`
	Body         string          `yaml:"body"`
	State        mission.State   `yaml:"state"`
	BaseRevision int             `yaml:"base_revision"`
	BaseHash     string          `yaml:"base_hash"`
}

func (s *App) editStep(h, id string, updated mission.Step, revision int, reset bool) (mission.Record, error) {
	r, e := s.Load(h)
	if e != nil {
		return r, e
	}
	idx, e := stepIndex(r.Mission, id)
	if e != nil {
		return r, e
	}
	if updated.ID != id {
		return r, mission.Problem("invalid_step", "step IDs are stable; they cannot be edited")
	}
	next := r.Mission
	next.Steps = append([]mission.Step{}, r.Mission.Steps...)
	next.Steps[idx] = updated
	if revision == 0 {
		revision = -1
	}
	return s.EditMission(h, next, revision, reset)
}

func (s *App) Define(h string, m mission.Mission, revision string) (any, error) {
	var problem *mission.DomainError
	if _, e := s.Records.Read(h); errors.As(e, &problem) && problem.Code == "not_found" {
		return s.Create(m)
	}
	if p, e := s.Definitions.EditPath(h); e == nil {
		if _, e := os.Stat(p); e == nil {
			if _, e := s.repair(h); e != nil {
				return nil, e
			}
		}
	}
	if e := s.rebaseline(h); e != nil {
		return nil, e
	}
	rev, e := revisionFlag(revision)
	if e != nil {
		return nil, e
	}
	r, e := s.EditMission(h, m, rev, false)
	if e != nil {
		return nil, e
	}
	return View(r), nil
}

func (s *App) EditMission(h string, next mission.Mission, revision int, reset bool) (mission.Record, error) {
	var tx pendingEdit
	r, e := s.Update(h, func(r *mission.Record) error {
		if revision > 0 && revision != r.State.Revision || revision < 0 {
			return mission.Problem("revision_conflict", "step changed since it was read; refresh and retry")
		}
		if r.DefinitionHash != r.State.SpecHash {
			return mission.Problem("brief_changed", "mission.md changed outside mission define; reconcile that change first")
		}
		next.ID, next.Schema, next.Created, next.Repo, next.Slug = r.Mission.ID, r.Mission.Schema, r.Mission.Created, r.Mission.Repo, r.Mission.Slug
		if next.Body == "" {
			next.Body = r.Mission.Body
		}
		mission.NormalizeMission(&next)
		if e := mission.Validate(next); e != nil {
			return e
		}
		b, e := s.Format.Markdown(next, next.Body)
		if e != nil {
			return e
		}
		hash := mission.Digest(b)
		if hash == r.State.SpecHash {
			return mission.ErrNoWrite
		}
		frozen := func(id string) error {
			if mission.Merged(r.Mission, r.State, id) {
				return mission.Problem("step_merged", "%s is merged and frozen", id)
			}
			if r.State.Steps[id].Status == "running" {
				return mission.Problem("busy", "%s is running; release or complete it before editing", id)
			}
			return nil
		}
		resetReview := func(step string) {
			ss := r.State.Steps[step]
			ss.Status, ss.Evidence = "pending", ""
			r.State.Steps[step] = ss
			for _, cp := range r.Mission.Checkpoints {
				if cp.After == step {
					r.State.Checkpoints[cp.ID] = mission.CheckState{Status: "not_reached"}
				}
			}
		}
		for _, cp := range r.Mission.Checkpoints {
			if !slices.Contains(next.Checkpoints, cp) {
				if e := frozen(cp.After); e != nil {
					return e
				}
				if r.State.Steps[cp.After].Status == "passed" {
					resetReview(cp.After)
				}
			}
		}
		for _, cp := range next.Checkpoints {
			if !slices.Contains(r.Mission.Checkpoints, cp) {
				if e := frozen(cp.After); e != nil {
					return e
				}
			}
		}
		before := map[string]mission.Step{}
		for i, st := range r.Mission.Steps {
			before[st.ID] = st
			if i >= len(next.Steps) || next.Steps[i].ID != st.ID {
				if e := frozen(st.ID); e != nil {
					return e
				}
			}
		}
		kept := map[string]bool{}
		edits := []mission.StepEdit{}
		for _, st := range next.Steps {
			kept[st.ID] = true
			old, ok := before[st.ID]
			if !ok {
				r.State.Steps[st.ID] = mission.StepState{Status: "pending"}
				continue
			}
			if mission.DefinitionHash(old) == mission.DefinitionHash(st) {
				continue
			}
			if e := frozen(st.ID); e != nil {
				return e
			}
			resetReview(st.ID)
			edits = append(edits, mission.StepEdit{Step: st.ID, At: mission.Now(), Before: old, After: st})
		}
		for id := range before {
			if !kept[id] {
				if e := frozen(id); e != nil {
					return e
				}
				delete(r.State.Steps, id)
			}
		}
		cps := map[string]bool{}
		for _, cp := range next.Checkpoints {
			cps[cp.ID] = true
			if _, ok := r.State.Checkpoints[cp.ID]; !ok {
				r.State.Checkpoints[cp.ID] = mission.CheckState{Status: "not_reached"}
			}
		}
		for id := range r.State.Checkpoints {
			if !cps[id] {
				delete(r.State.Checkpoints, id)
			}
		}
		if e := requireOpen(*r); e != nil {
			return e
		}
		baseRevision, baseHash := r.State.Revision, r.State.SpecHash
		r.Mission = next
		if r.State.Checkpoints[r.State.Pending].Status != "pending" {
			r.State.Pending = ""
			if ids := PendingReviews(*r); len(ids) > 0 {
				r.State.Pending = ids[0]
			}
		}
		if r.State.Status == mission.StatusWaiting && r.State.Pending == "" && r.State.Question == "" {
			r.State.Status = mission.StatusRunning
		}
		if r.State.Active == "" {
			if next, e := mission.NextStep(r.Mission, r.State); e == nil {
				r.State.Current = next.ID
			}
		}
		r.State.Edits = append(r.State.Edits, edits...)
		r.State.SpecHash = hash
		next := r.State
		next.Revision = baseRevision + 1
		tx = pendingEdit{Handle: h, Mission: r.Mission, Body: r.Mission.Body, State: next, BaseRevision: baseRevision, BaseHash: baseHash}
		p, e := s.Definitions.EditPath(h)
		if e != nil {
			return e
		}
		jb, e := yaml.Marshal(tx)
		if e != nil {
			return e
		}
		if len(jb) > 16<<20 {
			return mission.Problem("too_large", "step edit exceeds the 16 MiB journal limit")
		}
		if e = s.Files.Write(p, jb); e != nil {
			return e
		}
		r.DefinitionHash = hash
		return s.Definitions.WriteDefinition(h, b)
	})
	if e != nil || tx.Handle == "" {
		return r, e
	}
	p, e := s.Definitions.EditPath(h)
	if e != nil {
		return r, e
	}
	if e = os.Remove(p); e == nil {
		s.flushTracker(&r)
	}
	return r, e
}

func (s *App) replayEdit(r *mission.Record, tx pendingEdit) error {
	rec := mission.Record{Handle: tx.Handle, Mission: tx.Mission, State: tx.State}
	rec.Mission.Body = tx.Body
	if rec.Handle != rec.Mission.Repo+"/"+rec.Mission.Slug {
		return mission.Problem("identity_mismatch", "edit definition belongs to another mission")
	}
	if e := mission.Validate(rec.Mission); e != nil {
		return e
	}
	if rec.State.Mission != rec.Mission.ID {
		return mission.Problem("identity_mismatch", "edit state belongs to a different mission")
	}
	st := r.State
	oldState := st.Revision == tx.BaseRevision && st.SpecHash == tx.BaseHash
	newState := st.Revision == tx.State.Revision && st.SpecHash == tx.State.SpecHash
	if st.Mission != tx.State.Mission || (!oldState && !newState) {
		return mission.Problem("revision_conflict", "interrupted edit conflicts with current state; manual reconciliation required")
	}
	if r.DefinitionHash != tx.BaseHash && r.DefinitionHash != tx.State.SpecHash {
		return mission.Problem("brief_changed", "interrupted edit conflicts with mission.md; manual reconciliation required")
	}
	b, e := s.Format.Markdown(rec.Mission, rec.Mission.Body)
	if e != nil {
		return e
	}
	if mission.Digest(b) != tx.State.SpecHash {
		return mission.Problem("invalid_edit", "edit fingerprint does not match its definition")
	}
	rec.DefinitionHash = tx.State.SpecHash
	if e = s.Definitions.WriteDefinition(rec.Handle, b); e != nil {
		return e
	}
	if newState {
		rec.State = st
		*r = rec
		return mission.ErrNoWrite
	}
	rec.State.Revision = tx.BaseRevision
	*r = rec
	return nil
}

func (s *App) repair(h string) (mission.Record, error) {
	var r mission.Record
	p, e := s.Definitions.EditPath(h)
	if e != nil {
		return r, e
	}
	b, e := os.ReadFile(p)
	switch {
	case e == nil:
		if len(b) > 16<<20 {
			return r, mission.Problem("too_large", "edit journal exceeds 16 MiB")
		}
		var tx pendingEdit
		if e = yaml.Unmarshal(b, &tx); e != nil {
			return r, e
		}
		if tx.Handle != h {
			return r, mission.Problem("identity_mismatch", "edit journal belongs to another mission")
		}
		if e = requireOpen(mission.Record{Handle: h, Mission: tx.Mission, State: tx.State}); e != nil {
			return r, e
		}
		if r, e = s.updateThroughEdit(h, func(rec *mission.Record) error { return s.replayEdit(rec, tx) }); e != nil {
			return r, e
		}
		if e = os.Remove(p); e != nil {
			return r, e
		}
		s.flushTracker(&r)
	case os.IsNotExist(e):
		if r, e = s.Load(h); e != nil {
			return r, e
		}
		if e = requireOpen(r); e != nil {
			return r, e
		}
	default:
		return r, e
	}
	rec, e := s.Update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		adopted, e := s.adoptOrphans(r)
		if e != nil {
			return e
		}
		if adopted == 0 {
			return mission.ErrNoWrite
		}
		return nil
	})
	if e != nil {
		return r, e
	}
	return rec, nil
}

func (s *App) adoptOrphans(r *mission.Record) (int, error) {
	d, e := s.Files.Dir(r.Handle)
	if e != nil {
		return 0, e
	}
	ents, e := os.ReadDir(filepath.Join(d, "attempts"))
	if os.IsNotExist(e) {
		return 0, nil
	}
	if e != nil {
		return 0, e
	}
	known := map[int]bool{}
	for _, a := range r.State.Attempts {
		known[a.Sequence] = true
	}
	adopted := 0
	for _, ent := range ents {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".md") {
			continue
		}
		seq, e := strconv.Atoi(strings.TrimSuffix(name, ".md"))
		if e != nil || seq <= 0 || known[seq] {
			continue
		}
		b, e := os.ReadFile(filepath.Join(d, "attempts", name))
		if e != nil {
			return adopted, e
		}
		var a mission.Attempt
		if _, e = s.Format.ParseMarkdown(b, &a); e != nil {
			return adopted, mission.Problem("invalid_note", "attempt projection %s cannot be read: %v", name, e)
		}
		if a.Sequence != seq || a.ID == "" {
			return adopted, mission.Problem("identity_mismatch", "attempt projection %s does not describe itself", name)
		}
		r.State.Attempts = append(r.State.Attempts, a)
		known[seq] = true
		adopted++
	}
	if adopted == 0 {
		return 0, nil
	}
	sort.Slice(r.State.Attempts, func(i, j int) bool { return r.State.Attempts[i].Sequence < r.State.Attempts[j].Sequence })
	for _, a := range r.State.Attempts {
		if a.Status != "succeeded" || len(a.Verifications) == 0 || r.State.Steps[a.Step].Status == "passed" {
			continue
		}
		if mission.AllPassed(a.Verifications[len(a.Verifications)-1], attemptDefinition(*r, a)) {
			r.State.Steps[a.Step] = mission.StepState{Status: "passed", Attempt: a.ID, Evidence: a.Artifact}
		}
	}
	owner := ""
	for i := len(r.State.Attempts) - 1; i >= 0; i-- {
		a := r.State.Attempts[i]
		if !mission.Active(a) {
			continue
		}
		owner = a.ID
		r.State.Active = a.ID
		r.State.Current = a.Step
		r.State.Status = "running"
		r.State.Steps[a.Step] = mission.StepState{Status: "running", Attempt: a.ID}
		break
	}
	for i := range r.State.Attempts {
		a := &r.State.Attempts[i]
		if !mission.Active(*a) || a.ID == owner || r.State.Steps[a.Step].Status == "passed" {
			continue
		}
		a.Status = "interrupted"
		a.Ended, a.Updated = mission.Now(), mission.Now()
		a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "note", At: mission.Now(),
			Summary: "Repair closed this attempt: attempt " + owner + " owns the ledger"})
		r.State.Steps[a.Step] = mission.StepState{Status: "failed", Attempt: a.ID}
	}
	return adopted, nil
}
func assignedBrief(m mission.Mission, st mission.Step) string {
	return fmt.Sprintf("# Assigned step: %s — %s\n\n%s\n\n## Acceptance criteria\n%s\n\n## Required checks\n%s\n\nWrite the result to MISSION_ARTIFACT. Work only on this step.\n\n## Shared mission context\n%s\n", st.ID, st.Title, cmp.Or(st.Instructions, st.Title), cmp.Or(st.Acceptance, "Produce a useful result that satisfies this step and the mission goal."), strings.Join(mission.StepChecks(st), ", "), m.Body)
}
