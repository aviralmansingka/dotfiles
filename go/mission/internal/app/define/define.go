package define

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
)

type Definitions interface {
	EditPath(handle string) (string, error)
	WriteDefinition(handle string, data []byte) error
}

type Format interface {
	Markdown(v any, body string) ([]byte, error)
	ParseMarkdown(data []byte, v any) (string, error)
}

type Definer struct {
	Ledger      *ledger.Ledger
	Records     mission.Reader
	Definitions Definitions
	Files       artifacts.Files
	Format      Format
}

type pendingEdit struct {
	Handle       string          `yaml:"handle"`
	Mission      mission.Mission `yaml:"mission"`
	Body         string          `yaml:"body"`
	State        mission.State   `yaml:"state"`
	BaseRevision int             `yaml:"base_revision"`
	BaseHash     string          `yaml:"base_hash"`
}

func (s *Definer) EditStep(h, id string, updated mission.Step, revision int, reset bool) (mission.Record, error) {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return r, e
	}
	idx, e := r.Mission.StepIndex(id)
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

func (s *Definer) Define(h string, m mission.Mission, revision string, prepare ...func(*mission.State)) (any, error) {
	var problem *mission.DomainError
	if _, e := s.Records.Read(h); errors.As(e, &problem) && problem.Code == "not_found" {
		return s.Ledger.Create(m, prepare...)
	}
	if p, e := s.Definitions.EditPath(h); e == nil {
		if _, e := os.Stat(p); e == nil {
			if _, e := s.Repair(h); e != nil {
				return nil, e
			}
		}
	}
	if e := s.Ledger.Rebaseline(h); e != nil {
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
	return ledger.View(r), nil
}

func (s *Definer) EditMission(h string, next mission.Mission, revision int, reset bool) (mission.Record, error) {
	var tx pendingEdit
	r, e := s.Ledger.Update(h, func(r *mission.Record) error {
		if revision > 0 && revision != r.State.Revision || revision < 0 {
			return mission.Problem("revision_conflict", "step changed since it was read; refresh and retry")
		}
		if r.DefinitionHash != r.State.SpecHash {
			return mission.Problem("brief_changed", "mission.md changed outside mission define; reconcile that change first")
		}
		baseRevision, baseHash := r.State.Revision, r.State.SpecHash
		b, hash, e := s.redefine(r, next)
		if e != nil {
			return e
		}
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
		s.Ledger.Flush(&r)
	}
	return r, e
}

func (s *Definer) redefine(r *mission.Record, next mission.Mission) ([]byte, string, error) {
	next.ID, next.Schema, next.Created, next.Repo, next.Slug = r.Mission.ID, r.Mission.Schema, r.Mission.Created, r.Mission.Repo, r.Mission.Slug
	if next.Body == "" {
		next.Body = r.Mission.Body
	}
	mission.NormalizeMission(&next)
	if e := mission.Validate(next); e != nil {
		return nil, "", e
	}
	b, e := s.Format.Markdown(next, next.Body)
	if e != nil {
		return nil, "", e
	}
	hash := mission.Digest(b)
	if hash == r.State.SpecHash {
		return nil, "", mission.ErrNoWrite
	}
	return b, hash, r.Redefine(next, hash)
}

func (s *Definer) Preview(h string, next mission.Mission) (before, after mission.Record, brief []byte, e error) {
	if before, e = s.Ledger.Load(h); e != nil {
		return
	}
	if e = before.RequireOpen(); e != nil {
		return
	}
	if after, e = s.Ledger.Load(h); e != nil {
		return
	}
	if brief, _, e = s.redefine(&after, next); errors.Is(e, mission.ErrNoWrite) {
		e = mission.Problem("no_change", "the brief matches the current spec of %s", h)
	}
	return
}

func (s *Definer) Brief(h string) ([]byte, error) {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return nil, e
	}
	return s.Format.Markdown(r.Mission, r.Mission.Body)
}

func (s *Definer) Read(h string, brief []byte) (mission.Mission, error) {
	repo, slug, e := mission.SplitHandle(h)
	if e != nil {
		return mission.Mission{}, e
	}
	m := mission.Mission{Repo: repo, Slug: slug, Kind: "research"}
	body, e := s.Format.ParseMarkdown(brief, &m)
	m.Repo, m.Slug, m.Body = repo, slug, body
	return m, e
}

func (s *Definer) replayEdit(r *mission.Record, tx pendingEdit) error {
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

func (s *Definer) Repair(h string) (mission.Record, error) {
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
		if e = (mission.Record{Handle: h, Mission: tx.Mission, State: tx.State}).RequireOpen(); e != nil {
			return r, e
		}
		if r, e = s.Ledger.UpdateThroughEdit(h, func(rec *mission.Record) error { return s.replayEdit(rec, tx) }); e != nil {
			return r, e
		}
		if e = os.Remove(p); e != nil {
			return r, e
		}
		s.Ledger.Flush(&r)
	case os.IsNotExist(e):
		if r, e = s.Ledger.Load(h); e != nil {
			return r, e
		}
		if e = r.RequireOpen(); e != nil {
			return r, e
		}
	default:
		return r, e
	}
	rec, e := s.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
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

func (s *Definer) adoptOrphans(r *mission.Record) (int, error) {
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
	var found []mission.Attempt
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
			return len(found), e
		}
		var a mission.Attempt
		if _, e = s.Format.ParseMarkdown(b, &a); e != nil {
			return len(found), mission.Problem("invalid_note", "attempt projection %s cannot be read: %v", name, e)
		}
		if a.Sequence != seq || a.ID == "" {
			return len(found), mission.Problem("identity_mismatch", "attempt projection %s does not describe itself", name)
		}
		found = append(found, a)
		known[seq] = true
	}
	return r.AdoptAttempts(found), nil
}

func revisionFlag(v string) (int, error) {
	if strings.TrimSpace(v) == "" {
		return 0, nil
	}
	n, e := strconv.Atoi(v)
	if e != nil || n < 1 {
		return 0, mission.Problem("usage", "--revision must be a positive integer")
	}
	return n, nil
}
