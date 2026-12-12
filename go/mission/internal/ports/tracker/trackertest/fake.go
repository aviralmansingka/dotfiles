package trackertest

import (
	"encoding/json"
	"maps"
	"slices"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
)

type Call struct {
	Record tracker.Record
	Event  tracker.Event
}

type Fake struct {
	missions map[string][]byte
	Calls    []Call
	OnSync   func(tracker.Record, tracker.Event) (*mission.Ticket, error)
}

func (f *Fake) Create(m mission.Mission) (mission.Record, error) {
	handle := m.Repo + "/" + m.Slug
	if _, _, err := mission.SplitHandle(handle); err != nil {
		return mission.Record{}, err
	}
	if _, ok := f.missions[handle]; ok {
		return mission.Record{}, mission.Problem("exists", "mission %s already exists", handle)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return mission.Record{}, err
	}
	if f.missions == nil {
		f.missions = make(map[string][]byte)
	}
	f.missions[handle] = data
	return f.Read(handle)
}

func (f *Fake) Read(handle string) (mission.Record, error) {
	data, ok := f.missions[handle]
	if !ok {
		return mission.Record{}, mission.Problem("not_found", "mission %s not found", handle)
	}
	var m mission.Mission
	if err := json.Unmarshal(data, &m); err != nil {
		return mission.Record{}, err
	}
	mission.NormalizeMission(&m)
	hash := mission.Digest(data)
	return mission.Record{Handle: handle, Mission: m, State: mission.StateFor(m, hash), DefinitionHash: hash}, nil
}

func (f *Fake) List() ([]mission.Record, error) {
	out := make([]mission.Record, 0, len(f.missions))
	for _, h := range slices.Sorted(maps.Keys(f.missions)) {
		r, err := f.Read(h)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (f *Fake) Sync(r tracker.Record, event tracker.Event) (*mission.Ticket, error) {
	f.Calls = append(f.Calls, Call{Record: r, Event: event})
	if f.OnSync != nil {
		return f.OnSync(r, event)
	}
	return nil, nil
}
