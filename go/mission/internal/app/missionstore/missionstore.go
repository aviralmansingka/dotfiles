package missionstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

type Format interface {
	Markdown(v any, body string) ([]byte, error)
	ParseMarkdown(data []byte, v any) (string, error)
}

type Edits interface {
	EditPath(handle string) (string, error)
}

type Store struct {
	artifacts.Files
	Format
	Edits
	Runtime  missions.Missions
	Queue    missions.Outbox
	Registry missions.Repos
	Blobs    blob.Store
	Host     func() (string, error)
	Timeout  time.Duration
	Report   func(error)
}

const saveAttempts = 5

func (s *Store) ctx() (context.Context, context.CancelFunc) {
	d := s.Timeout
	if d == 0 {
		d = 30 * time.Second
	}
	return context.WithTimeout(context.Background(), d)
}

func notFound(handle string, err error) error {
	if errors.Is(err, bus.ErrNotFound) {
		return mission.Problem("not_found", "mission %s not found", handle)
	}
	return err
}

func (s *Store) hash(m mission.Mission) (string, error) {
	b, err := s.Markdown(m, m.Body)
	if err != nil {
		return "", err
	}
	return mission.Digest(b), nil
}

func (s *Store) Read(handle string) (mission.Record, error) { return s.read(handle, false) }

func (s *Store) read(handle string, throughEdit bool) (mission.Record, error) {
	if _, _, err := mission.SplitHandle(handle); err != nil {
		return mission.Record{}, err
	}
	if !throughEdit {
		p, err := s.EditPath(handle)
		if err != nil {
			return mission.Record{}, err
		}
		if _, err := os.Stat(p); err == nil {
			return mission.Record{}, mission.Problem("edit_pending", "step edit was interrupted; replay it with mission define %s --file BRIEF", handle)
		} else if !os.IsNotExist(err) {
			return mission.Record{}, err
		}
	}
	ctx, cancel := s.ctx()
	defer cancel()
	d, err := s.Runtime.Mission(ctx, handle)
	if err != nil {
		return mission.Record{}, notFound(handle, err)
	}
	r, err := decode(d)
	if err != nil {
		return r, err
	}
	q, err := s.Queue.Outbox(ctx, handle)
	if err != nil {
		return r, err
	}
	for _, o := range q {
		r.State.Outbox = append(r.State.Outbox, o.Event)
	}
	return r, nil
}

func decode(d missions.Doc) (mission.Record, error) {
	r, err := missions.Decode(d)
	if err != nil {
		return r, mission.Problem("invalid_note", "%v", err)
	}
	mission.NormalizeMission(&r.Mission)
	mission.MigrateState(r.Mission, &r.State)
	return r, nil
}

func (s *Store) List() ([]mission.Record, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	docs, err := s.Runtime.Missions(ctx, missions.Filter{})
	if err != nil {
		return nil, err
	}
	out := []mission.Record{}
	for _, d := range docs {
		r, err := decode(d)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) Update(handle, writer string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.update(handle, writer, false, fn)
}

func (s *Store) UpdatePending(handle, writer string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.update(handle, writer, true, fn)
}

func (s *Store) update(handle, writer string, throughEdit bool, fn func(*mission.Record) error) (mission.Record, error) {
	for attempt := 1; ; attempt++ {
		r, err := s.read(handle, throughEdit)
		if err != nil {
			return r, err
		}
		before := slices.Clone(r.State.Outbox)
		known := Evidence(r)
		if err := fn(&r); err != nil {
			if errors.Is(err, mission.ErrNoWrite) {
				return r, nil
			}
			return r, err
		}
		var out []missions.Outbound
		for _, p := range r.State.Outbox {
			if !slices.ContainsFunc(before, func(b mission.PendingSync) bool { return b.ID == p.ID }) {
				out = append(out, missions.Outbound{Event: p})
			}
		}
		base := r.State.Revision
		r.State.Revision++
		r.State.Schema = mission.StateSchema
		d, err := missions.Encode(r)
		if err != nil {
			return r, err
		}
		ctx, cancel := s.ctx()
		_, err = s.Runtime.SaveMission(ctx, d, base, writer, out)
		cancel()
		switch {
		case err == nil:
			uploads{files: s.Files, blobs: s.Blobs, report: s.Report}.put(r, known, s.ctx)
			return r, nil
		case errors.Is(err, bus.ErrConflict) && attempt < saveAttempts:
			continue
		case errors.Is(err, bus.ErrConflict):
			return r, mission.Problem("revision_conflict", "the ledger moved after this record was read at revision %d; reload and retry", base)
		}
		return r, err
	}
}

func (s *Store) CreateQueued(m mission.Mission, events []mission.PendingSync) (mission.Record, error) {
	return s.create(m, events, func(*mission.State) {})
}

func (s *Store) Adopt(m mission.Mission, t mission.Ticket, closed []string, event mission.PendingSync) (mission.Record, error) {
	if err := mission.Validate(m); err != nil {
		return mission.Record{}, err
	}
	return s.create(m, []mission.PendingSync{event}, func(st *mission.State) {
		st.Ticket = &t
		for _, id := range closed {
			if ss, ok := st.Steps[id]; ok {
				ss.Status = mission.StepPassed
				st.Steps[id] = ss
			}
			if cs, ok := st.Checkpoints[id]; ok {
				cs.Status = mission.CheckpointAccepted
				st.Checkpoints[id] = cs
			}
		}
	})
}

func (s *Store) create(m mission.Mission, events []mission.PendingSync, with func(*mission.State)) (mission.Record, error) {
	h := m.Repo + "/" + m.Slug
	hash, err := s.hash(m)
	if err != nil {
		return mission.Record{}, err
	}
	st := mission.StateFor(m, hash)
	st.Outbox = events
	with(&st)
	rec := mission.Record{Handle: h, Mission: m, State: st, DefinitionHash: hash}
	d, err := missions.Encode(rec)
	if err != nil {
		return rec, err
	}
	var out []missions.Outbound
	for _, e := range events {
		out = append(out, missions.Outbound{Event: e})
	}
	ctx, cancel := s.ctx()
	defer cancel()
	switch err := s.Runtime.CreateMission(ctx, d, out); {
	case errors.Is(err, bus.ErrConflict):
		return rec, mission.Problem("exists", "mission %s already exists; inspect it instead of overwriting", h)
	case errors.Is(err, bus.ErrInvalid):
		return rec, mission.Problem("invalid_mission", "%v", err)
	case err != nil:
		return rec, err
	}
	return rec, nil
}

func (s *Store) WriteDefinition(string, []byte) error { return nil }

func (s *Store) Flush(handle string, send func(mission.Record, mission.PendingSync) (*mission.Ticket, error)) error {
	ctx, cancel := s.ctx()
	defer cancel()
	q, err := s.Queue.Outbox(ctx, handle)
	if err != nil {
		return err
	}
	for _, o := range q {
		r, err := s.Read(handle)
		if err != nil {
			return err
		}
		ticket, err := send(r, o.Event)
		if err != nil {
			if rerr := s.Queue.RetryOutbox(ctx, handle, o.Event.ID, time.Now().Add(time.Minute), err.Error()); rerr != nil {
				return errors.Join(err, rerr)
			}
			return err
		}
		if err := s.Queue.AckOutbox(ctx, handle, o.Event.ID, ticket); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Repo(slug string) (mission.Repo, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	r, err := s.Registry.MissionRepo(ctx, slug)
	if errors.Is(err, bus.ErrNotFound) {
		return r, mission.Problem("repo_not_registered", "register %s with mission repo add first", slug)
	}
	return r, err
}

func (s *Store) Repos() ([]mission.Repo, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	return s.Registry.MissionRepos(ctx)
}

func (s *Store) AddRepo(slug, checkout, remote string, settings ...mission.TrackerSettings) (mission.Repo, error) {
	var r mission.Repo
	if !mission.ValidSlug(slug) {
		return r, mission.Problem("invalid_slug", "repository slug must be 3–64 lowercase letters/digits/hyphens")
	}
	c, err := filepath.Abs(checkout)
	if err != nil {
		return r, err
	}
	if c, err = filepath.EvalSymlinks(c); err != nil {
		return r, mission.Problem("invalid_checkout", "checkout must be an existing directory")
	}
	if st, err := os.Stat(c); err != nil || !st.IsDir() {
		return r, mission.Problem("invalid_checkout", "checkout must be an existing directory")
	}
	host := os.Hostname
	if s.Host != nil {
		host = s.Host
	}
	name, err := host()
	if err != nil {
		return r, err
	}
	next := mission.Repo{Slug: slug, Remote: remote, Bindings: map[string]string{name: c}}
	existing, err := s.Repo(slug)
	registered := err == nil
	if err != nil {
		var p *mission.DomainError
		if !errors.As(err, &p) || p.Code != "repo_not_registered" {
			return r, err
		}
		next.Tracker = "none"
	}
	if len(settings) > 0 && settings[0].Tracker != "" {
		next.TrackerSettings = settings[0]
		if registered && (existing.Tracker != next.Tracker || existing.GitHubRepo != next.GitHubRepo || existing.LinearTeam != next.LinearTeam) {
			if err := s.trackerFree(slug); err != nil {
				return r, err
			}
		}
	}
	ctx, cancel := s.ctx()
	defer cancel()
	return s.Registry.PutMissionRepo(ctx, next)
}

func (s *Store) trackerFree(slug string) error {
	ctx, cancel := s.ctx()
	defer cancel()
	docs, err := s.Runtime.Missions(ctx, missions.Filter{Repo: slug})
	if err != nil {
		return err
	}
	var handles []string
	for _, d := range docs {
		q, err := s.Queue.Outbox(ctx, d.Handle)
		if err != nil {
			return err
		}
		if d.Ticket != nil || len(q) > 0 {
			handles = append(handles, d.Handle)
		}
	}
	if len(handles) > 0 {
		return mission.Problem("tracker_in_use", "cannot switch tracker: tickets or pending writes for %s", strings.Join(handles, ", "))
	}
	return nil
}

func Evidence(r mission.Record) []mission.Evidence {
	var out []mission.Evidence
	for _, a := range r.State.Attempts {
		if a.ArtifactHash != "" {
			out = append(out, mission.Evidence{Path: a.Artifact, Hash: a.ArtifactHash})
		}
		out = append(out, a.Evidence...)
		for _, p := range a.Progress {
			out = append(out, p.Evidence...)
		}
		for _, v := range a.Verifications {
			for _, c := range v.Results {
				out = append(out, c.Evidence...)
			}
		}
	}
	return out
}

type uploads struct {
	files  artifacts.Files
	blobs  blob.Store
	report func(error)
}

func (u uploads) put(r mission.Record, known []mission.Evidence, timeout func() (context.Context, context.CancelFunc)) {
	if u.blobs == nil {
		return
	}
	seen := map[string]bool{}
	for _, e := range known {
		seen[e.Hash] = true
	}
	ctx, cancel := timeout()
	defer cancel()
	for _, e := range Evidence(r) {
		sha, ok := strings.CutPrefix(e.Hash, "sha256:")
		if !ok || seen[e.Hash] || !blob.ValidSHA(sha) {
			continue
		}
		seen[e.Hash] = true
		p, err := u.files.Path(r.Mission.Repo, r.Mission.Slug, e.Path)
		if err != nil {
			u.fail(err)
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil || mission.Digest(data) != e.Hash {
			continue
		}
		u.fail(u.blobs.Put(ctx, sha, data))
	}
}

func (u uploads) fail(err error) {
	if err != nil && u.report != nil {
		u.report(fmt.Errorf("evidence upload: %w", err))
	}
}
