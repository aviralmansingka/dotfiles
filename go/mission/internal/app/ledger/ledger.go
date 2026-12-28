package ledger

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/git"
	"mission.local/prototype/internal/ports/missions"
)

type Records interface {
	mission.Reader
	Update(handle, writer string, fn func(*mission.Record) error) (mission.Record, error)
	UpdatePending(handle, writer string, fn func(*mission.Record) error) (mission.Record, error)
	CreateQueued(mission.Mission, []mission.PendingSync, ...func(*mission.State)) (mission.Record, error)
}

type Outbox interface {
	Flush(handle string, send func(mission.Record, mission.PendingSync) (*mission.Ticket, error)) error
}

type Ledger struct {
	Records   Records
	Repos     missions.Registry
	Files     artifacts.Files
	Outbox    Outbox
	Checkouts git.Checkouts
	Refs      git.Refs
	Tracked   func(mission.Repo) bool
	Push      func(handle string) error
	tracked   bool
	Bus       func() (bus.Store, error)
	Projects  func() ([]mission.Project, error)
	Writer    string
	preparing bool
}

func (s *Ledger) Load(handle string) (mission.Record, error) {
	r, e := s.Records.Read(handle)
	if e != nil {
		return r, e
	}
	if e = checkRecord(r); e != nil {
		return r, e
	}
	return r, nil
}

func (s *Ledger) List() ([]mission.Record, error) {
	recs, e := s.Records.List()
	if e != nil {
		return nil, e
	}
	for _, r := range recs {
		if e = checkRecord(r); e != nil {
			return nil, e
		}
	}
	return recs, nil
}

func (s *Ledger) Update(handle string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.updateProjected(handle, false, func(r *mission.Record) error {
		if e := checkRecord(*r); e != nil {
			return e
		}
		return fn(r)
	})
}

func (s *Ledger) UpdateThroughEdit(handle string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.updateProjected(handle, true, fn)
}

func (s Ledger) Preparing() *Ledger {
	s.preparing = true
	return &s
}

func (s Ledger) Rebaseline(h string) error {
	s.Writer += ": brief re-baselined"
	_, e := s.updateProjected(h, false, func(r *mission.Record) error {
		if !r.Rebaseline() {
			return mission.ErrNoWrite
		}
		return nil
	})
	return e
}

func (s Ledger) updateProjected(handle string, pending bool, fn func(*mission.Record) error) (mission.Record, error) {
	update := s.Records.Update
	if pending {
		update = s.Records.UpdatePending
	}
	var posts []ledgerPost
	var holders map[string]string
	var events []mission.PendingSync
	var editing bool
	r, e := update(handle, s.Writer, func(r *mission.Record) error {
		if err := s.selectTracker(r.Mission.Repo); err != nil {
			return err
		}
		before := snapshotLedger(*r)
		hash, definition := r.State.SpecHash, r.DefinitionHash
		if e := fn(r); e != nil {
			return e
		}
		r.State.KeepThreads(before.steps)
		posts, holders = before.posts(*r), before.holders
		editing = pending || definition != r.DefinitionHash
		events = s.trackerEvents(*r, posts, hash != r.State.SpecHash, before.decisions)
		if s.tracked && len(events) != 0 {
			if r.State.Ticket == nil && len(r.State.Outbox) == 0 {
				for _, step := range r.Mission.Steps {
					if ss := before.steps[step.ID]; ss.Status == mission.StepPassed && r.State.Passed(step.ID) {
						r.State.Outbox = append(r.State.Outbox, mission.PendingSync{ID: r.Mission.ID + "/backfill/" + step.ID, Kind: "backfill", Step: step.ID, Attempt: ss.Attempt})
					}
				}
			}
			r.State.Outbox = append(r.State.Outbox, events...)
		}
		return nil
	})
	if committedProjection(e) {
		threadHolds{&s}.update(r, holders, posts)
		s.project(&r, posts)
		if len(events) != 0 && !editing {
			s.syncTracker(&r)
		}
	}
	return r, e
}

func (s Ledger) Create(m mission.Mission, prepare ...func(*mission.State)) (mission.Record, error) {
	var rec mission.Record
	mission.NormalizeMission(&m)
	if e := mission.Validate(m); e != nil {
		return rec, e
	}
	if e := s.selectTracker(m.Repo); e != nil {
		return rec, e
	}
	if repo, e := s.Repos.Repo(m.Repo); e == nil && repo.Tracker == "" {
		return rec, mission.Problem("tracker_unset", "choose where %s missions live first:\n  mission repo add %s --checkout DIR --tracker github --github-repo OWNER/REPO\n  mission repo add %s --checkout DIR --tracker linear --linear-team KEY\n  mission repo add %s --checkout DIR --tracker none", m.Repo, m.Repo, m.Repo, m.Repo)
	}
	m.ID = mission.UID("mission-")
	m.Schema = 1
	m.Created = mission.Now()
	if m.Body == "" {
		m.Body = "# " + m.Title + "\n\n## Goal\n" + m.Goal + "\n\nStep instructions, acceptance criteria and checks are defined in frontmatter.\n"
	}
	var queue []mission.PendingSync
	if s.tracked {
		queue = []mission.PendingSync{{ID: m.ID + "/define", Kind: "define"}}
	}
	rec, err := s.Records.CreateQueued(m, queue, prepare...)
	if err == nil {
		s.syncTracker(&rec)
	}
	return rec, err
}

func checkRecord(r mission.Record) error {
	if e := mission.Validate(r.Mission); e != nil {
		return e
	}
	repo, slug, ok := strings.Cut(r.Handle, "/")
	if !ok || r.Mission.Repo != repo || r.Mission.Slug != slug {
		return mission.Problem("identity_mismatch", "mission metadata does not match its directory")
	}
	if r.State.Mission != r.Mission.ID {
		return mission.Problem("identity_mismatch", "state belongs to another mission")
	}
	return nil
}
