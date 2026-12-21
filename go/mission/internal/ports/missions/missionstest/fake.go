package missionstest

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

type Fake struct {
	Now func() time.Time

	mu       sync.Mutex
	docs     map[string]missions.Doc
	journal  map[string][]missions.JournalEntry
	outbox   []fakeOutbound
	seq      int64
	repos    map[string]mission.Repo
	projects map[string]mission.Project
}

type fakeOutbound struct {
	missions.Outbound
	lease time.Time
}

func NewFake() *Fake {
	return &Fake{docs: map[string]missions.Doc{}, journal: map[string][]missions.JournalEntry{}, repos: map[string]mission.Repo{}, projects: map[string]mission.Project{}}
}

func (f *Fake) now() time.Time {
	if f.Now != nil {
		return f.Now().UTC()
	}
	return time.Now().UTC()
}

func (f *Fake) CreateMission(_ context.Context, d missions.Doc, out []missions.Outbound) error {
	if err := missions.CheckDoc(d); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.docs[d.Handle]; ok {
		return fmt.Errorf("%w: mission %s already exists", bus.ErrConflict, d.Handle)
	}
	for _, other := range f.docs {
		if other.MissionID == d.MissionID {
			return fmt.Errorf("%w: mission id %s is already %s", bus.ErrConflict, d.MissionID, other.Handle)
		}
	}
	d.UpdatedAt = f.now()
	f.docs[d.Handle] = d
	f.journal[d.Handle] = append(f.journal[d.Handle], missions.JournalEntry{Revision: d.Revision, Writer: "create", Result: missions.Saved, At: d.UpdatedAt})
	f.enqueue(d.Handle, out)
	return nil
}

func (f *Fake) enqueue(handle string, out []missions.Outbound) {
	for _, o := range out {
		if slices.ContainsFunc(f.outbox, func(x fakeOutbound) bool { return x.Handle == handle && x.Event.ID == o.Event.ID }) {
			continue
		}
		f.seq++
		o.Handle, o.Seq, o.Tries, o.Error = handle, f.seq, 0, ""
		o.NextAt = f.now()
		f.outbox = append(f.outbox, fakeOutbound{Outbound: o})
	}
}

func (f *Fake) Mission(_ context.Context, handle string) (missions.Doc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.docs[handle]
	if !ok {
		return d, fmt.Errorf("%w: mission %s", bus.ErrNotFound, handle)
	}
	return d, nil
}

func (f *Fake) Missions(_ context.Context, filter missions.Filter) ([]missions.Doc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []missions.Doc{}
	for _, d := range f.docs {
		if filter.Match(d) {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b missions.Doc) int { return cmp.Compare(a.Handle, b.Handle) })
	return out, nil
}

func (f *Fake) SaveMission(_ context.Context, d missions.Doc, base int, writer string, out []missions.Outbound) (missions.Doc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	stored, ok := f.docs[d.Handle]
	if !ok {
		return d, fmt.Errorf("%w: mission %s", bus.ErrNotFound, d.Handle)
	}
	if err := missions.CheckSave(stored, d, base); err != nil {
		return d, err
	}
	at := f.now()
	if stored.Revision != base {
		f.journal[d.Handle] = append(f.journal[d.Handle], missions.JournalEntry{Revision: d.Revision, Base: base, Writer: writer, Result: missions.Refused, At: at})
		return stored, missions.Conflict(d.Handle, stored.Revision, base)
	}
	d.Ticket, d.UpdatedAt = stored.Ticket, at
	f.docs[d.Handle] = d
	f.journal[d.Handle] = append(f.journal[d.Handle], missions.JournalEntry{Revision: d.Revision, Base: base, Writer: writer, Result: missions.Saved, At: at})
	f.enqueue(d.Handle, out)
	return d, nil
}

func (f *Fake) MissionJournal(_ context.Context, handle string) ([]missions.JournalEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.journal[handle]), nil
}

func (f *Fake) ClaimOutbox(_ context.Context, limit int, lease time.Duration) ([]missions.Outbound, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	seen := map[string]bool{}
	var out []missions.Outbound
	for i := range f.outbox {
		o := &f.outbox[i]
		if seen[o.Handle] {
			continue
		}
		seen[o.Handle] = true
		if len(out) == limit || o.NextAt.After(now) || o.lease.After(now) {
			continue
		}
		o.Tries++
		o.lease = now.Add(lease)
		out = append(out, o.Outbound)
	}
	return out, nil
}

func (f *Fake) AckOutbox(_ context.Context, handle, id string, ticket *mission.Ticket) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outbox = slices.DeleteFunc(f.outbox, func(o fakeOutbound) bool { return o.Handle == handle && o.Event.ID == id })
	if d, ok := f.docs[handle]; ok && ticket != nil {
		t := *ticket
		d.Ticket = &t
		f.docs[handle] = d
	}
	return nil
}

func (f *Fake) RetryOutbox(_ context.Context, handle, id string, at time.Time, cause string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.outbox {
		if o := &f.outbox[i]; o.Handle == handle && o.Event.ID == id {
			o.NextAt, o.Error, o.lease = at.UTC(), cause, time.Time{}
		}
	}
	return nil
}

func (f *Fake) Outbox(_ context.Context, handle string) ([]missions.Outbound, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []missions.Outbound{}
	for _, o := range f.outbox {
		if handle == "" || o.Handle == handle {
			out = append(out, o.Outbound)
		}
	}
	return out, nil
}

func (f *Fake) MissionRepo(_ context.Context, slug string) (mission.Repo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.repos[slug]
	if !ok {
		return r, fmt.Errorf("%w: repo %s is not registered", bus.ErrNotFound, slug)
	}
	return r, nil
}

func (f *Fake) MissionRepos(_ context.Context) ([]mission.Repo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []mission.Repo{}
	for _, r := range f.repos {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b mission.Repo) int { return cmp.Compare(a.Slug, b.Slug) })
	return out, nil
}

func (f *Fake) PutMissionRepo(_ context.Context, r mission.Repo) (mission.Repo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	merged, err := missions.MergeRepo(f.repos[r.Slug], r)
	if err != nil {
		return r, err
	}
	f.repos[r.Slug] = merged
	return merged, nil
}

func (f *Fake) MissionProjects(_ context.Context) ([]mission.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []mission.Project{}
	for _, p := range f.projects {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b mission.Project) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (f *Fake) PutMissionProject(_ context.Context, p mission.Project) error {
	if err := missions.CheckProject(p); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.repos[p.Repo]; !ok {
		return fmt.Errorf("%w: repo %s is not registered", bus.ErrNotFound, p.Repo)
	}
	f.projects[p.Name] = p
	return nil
}

func (f *Fake) DeleteMissionProject(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.projects[name]; !ok {
		return fmt.Errorf("%w: project %s", bus.ErrNotFound, name)
	}
	delete(f.projects, name)
	return nil
}
