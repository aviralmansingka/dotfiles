package main

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type Vault interface {
	mission.Repository
	Path(parts ...string) (string, error)
	Create(m mission.Mission) (mission.Record, error)
	AddRepo(slug, checkout, remote string) (mission.Repo, error)
	Repo(slug string) (mission.Repo, error)
	EditPath(handle string) (string, error)
	UpdatePending(handle, writer string, fn func(*mission.Record) error) (mission.Record, error)
}

type App struct {
	Repo      Vault
	Checks    mission.Checker
	Catalog   mission.Catalog
	Worktrees mission.Workspace
	Beats     Heartbeats
	Bus       func() (bus.Store, error)
	writer    string
}

func newApp(v Vault, checks mission.Checker, catalog mission.Catalog, worktrees mission.Workspace, writer string) *App {
	beats := &busBeats{}
	return &App{Repo: v, Checks: checks, Catalog: catalog, Worktrees: worktrees, Beats: beats, Bus: beats.bus, writer: writer}
}

func (s *App) load(handle string) (mission.Record, error) {
	r, e := s.Repo.Read(handle)
	if e != nil {
		return r, e
	}
	if e = checkRecord(r); e != nil {
		return r, e
	}
	return r, nil
}

func (s *App) list() ([]mission.Record, error) {
	recs, e := s.Repo.List()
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

func (s *App) update(handle string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.updateProjected(handle, false, func(r *mission.Record) error {
		if e := checkRecord(*r); e != nil {
			return e
		}
		return fn(r)
	})
}

func (s *App) updateThroughEdit(handle string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.updateProjected(handle, true, fn)
}

func (s *App) updateProjected(handle string, pending bool, fn func(*mission.Record) error) (mission.Record, error) {
	update := s.Repo.Update
	if pending {
		update = s.Repo.UpdatePending
	}
	var posts []ledgerPost
	r, e := update(handle, s.writer, func(r *mission.Record) error {
		before := snapshotLedger(*r)
		if e := fn(r); e != nil {
			return e
		}
		for id, ss := range r.State.Steps {
			if ss.ThreadID == 0 {
				ss.ThreadID = before.steps[id].ThreadID
				r.State.Steps[id] = ss
			}
		}
		posts = before.posts(*r)
		return nil
	})
	if committedProjection(e) {
		s.projectLedger(&r, posts)
	}
	return r, e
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
