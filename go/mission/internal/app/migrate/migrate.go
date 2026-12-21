package migrate

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

type Legacy interface {
	mission.Reader
	Repos() ([]mission.Repo, error)
}

type Importer struct {
	Legacy   Legacy
	Missions missions.Missions
	Repos    missions.Repos
}

type Options struct {
	DryRun        bool
	IncludeActive bool
	Only          string
}

const (
	Import  = "import"
	Present = "present"
	Refused = "refused"
)

type Outcome struct {
	Handle   string `json:"handle"`
	Action   string `json:"action"`
	Revision int    `json:"revision"`
	Status   string `json:"status"`
	Outbox   int    `json:"outbox,omitempty"`
	Ticket   string `json:"ticket,omitempty"`
	Files    int    `json:"files,omitempty"`
	Note     string `json:"note,omitempty"`
}

type RepoOutcome struct {
	Slug     string            `json:"slug"`
	Tracker  string            `json:"tracker"`
	Action   string            `json:"action"`
	Bindings map[string]string `json:"checkouts"`
}

type Report struct {
	DryRun   bool          `json:"dry_run"`
	Repos    []RepoOutcome `json:"repos"`
	Missions []Outcome     `json:"missions"`
}

func (r Report) Imported() []Outcome {
	var out []Outcome
	for _, o := range r.Missions {
		if o.Action == Import {
			out = append(out, o)
		}
	}
	return out
}

func (r Report) Refused() []Outcome {
	var out []Outcome
	for _, o := range r.Missions {
		if o.Action == Refused {
			out = append(out, o)
		}
	}
	return out
}

func (m *Importer) Run(ctx context.Context, opt Options) (Report, error) {
	rep := Report{DryRun: opt.DryRun, Repos: []RepoOutcome{}, Missions: []Outcome{}}
	repos, err := m.Legacy.Repos()
	if err != nil {
		return rep, err
	}
	for _, r := range repos {
		if r.Tracker == "vault" {
			r.Tracker = ""
		}
		o := RepoOutcome{Slug: r.Slug, Tracker: r.Tracker, Action: Import, Bindings: r.Bindings}
		if _, err := m.Repos.MissionRepo(ctx, r.Slug); err == nil {
			o.Action = Present
		} else if !errors.Is(err, bus.ErrNotFound) {
			return rep, err
		}
		if !opt.DryRun {
			if _, err := m.Repos.PutMissionRepo(ctx, r); err != nil {
				return rep, fmt.Errorf("repo %s: %w", r.Slug, err)
			}
		}
		rep.Repos = append(rep.Repos, o)
	}
	recs, err := m.Legacy.List()
	if err != nil {
		return rep, err
	}
	for _, r := range recs {
		if opt.Only != "" && r.Handle != opt.Only {
			continue
		}
		o, err := m.one(ctx, r, opt)
		if err != nil {
			return rep, fmt.Errorf("%s: %w", r.Handle, err)
		}
		rep.Missions = append(rep.Missions, o)
	}
	return rep, nil
}

func (m *Importer) one(ctx context.Context, r mission.Record, opt Options) (Outcome, error) {
	o := Outcome{Handle: r.Handle, Action: Import, Revision: r.State.Revision, Status: string(r.State.Status), Outbox: len(r.State.Outbox)}
	if r.State.Ticket != nil {
		o.Ticket = r.State.Ticket.URL
	}
	stored, err := m.Missions.Mission(ctx, r.Handle)
	switch {
	case err == nil && stored.MissionID != r.Mission.ID:
		o.Action, o.Note = Refused, fmt.Sprintf("the bus already holds %s as mission %s", r.Handle, stored.MissionID)
		return o, nil
	case err == nil && stored.Revision >= r.State.Revision:
		o.Action, o.Note = Present, fmt.Sprintf("the bus holds revision %d", stored.Revision)
		return o, nil
	case err == nil:
		o.Action, o.Note = Refused, fmt.Sprintf("the bus holds revision %d but the vault moved on to %d; reconcile by hand", stored.Revision, r.State.Revision)
		return o, nil
	case !errors.Is(err, bus.ErrNotFound):
		return o, err
	}
	if r.State.Active != "" && !opt.IncludeActive {
		o.Action, o.Note = Refused, fmt.Sprintf("run %s still holds a step; stop or release it first, or pass --include-active", r.State.Active)
		return o, nil
	}
	d, err := missions.Encode(r)
	if err != nil {
		return o, err
	}
	want, err := missions.Decode(d)
	if err != nil {
		return o, err
	}
	if opt.DryRun {
		return o, nil
	}
	var out []missions.Outbound
	for _, p := range r.State.Outbox {
		out = append(out, missions.Outbound{Event: p})
	}
	if err := m.Missions.CreateMission(ctx, d, out); err != nil {
		return o, err
	}
	back, err := m.Missions.Mission(ctx, r.Handle)
	if err != nil {
		return o, err
	}
	got, err := missions.Decode(back)
	if err != nil {
		return o, err
	}
	if !reflect.DeepEqual(got, want) {
		return o, fmt.Errorf("the imported record does not read back as written")
	}
	return o, nil
}
