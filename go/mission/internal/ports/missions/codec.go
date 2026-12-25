package missions

import (
	"encoding/json"
	"fmt"
	"maps"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func Encode(r mission.Record) (Doc, error) {
	spec, err := yaml.Marshal(r.Mission)
	if err != nil {
		return Doc{}, err
	}
	st := r.State
	st.Outbox, st.Ticket = nil, nil
	state, err := yaml.Marshal(st)
	if err != nil {
		return Doc{}, err
	}
	return Doc{
		Handle: r.Handle, MissionID: r.Mission.ID, Repo: r.Mission.Repo,
		Spec: string(spec), Body: r.Mission.Body, Definition: r.DefinitionHash,
		State: string(state), Status: string(r.State.Status), Revision: r.State.Revision, Ticket: r.State.Ticket,
	}, nil
}

func Decode(d Doc) (mission.Record, error) {
	r := mission.Record{Handle: d.Handle, DefinitionHash: d.Definition}
	if err := yaml.Unmarshal([]byte(d.Spec), &r.Mission); err != nil {
		return r, fmt.Errorf("mission %s spec: %w", d.Handle, err)
	}
	r.Mission.Body = d.Body
	if err := yaml.Unmarshal([]byte(d.State), &r.State); err != nil {
		return r, fmt.Errorf("mission %s state: %w", d.Handle, err)
	}
	r.State.Ticket = d.Ticket
	r.State.Revision = d.Revision
	return r, nil
}

func CheckDoc(d Doc) error {
	repo, slug, err := mission.SplitHandle(d.Handle)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %v", bus.ErrInvalid, err)
	case d.MissionID == "":
		return fmt.Errorf("%w: mission %s has no id", bus.ErrInvalid, d.Handle)
	case d.Repo != repo:
		return fmt.Errorf("%w: mission %s belongs to repo %s, not %s", bus.ErrInvalid, d.Handle, repo, d.Repo)
	case slug == "" || d.Spec == "" || d.State == "":
		return fmt.Errorf("%w: mission %s is incomplete", bus.ErrInvalid, d.Handle)
	}
	return nil
}

func CheckSave(stored Doc, next Doc, base int) error {
	if err := CheckDoc(next); err != nil {
		return err
	}
	if stored.MissionID != next.MissionID {
		return fmt.Errorf("%w: %s holds mission %s, not %s", bus.ErrInvalid, next.Handle, stored.MissionID, next.MissionID)
	}
	if next.Revision != base+1 {
		return fmt.Errorf("%w: revision %d does not follow %d", bus.ErrInvalid, next.Revision, base)
	}
	return nil
}

func Conflict(handle string, stored, base int) error {
	return fmt.Errorf("%w: %s moved to revision %d after it was read at revision %d; reload and retry", bus.ErrConflict, handle, stored, base)
}

func Finished(status string) bool { return mission.MissionStatus(status).Finished() }

func (f Filter) Match(d Doc) bool {
	return (f.Repo == "" || f.Repo == d.Repo) && (!f.Open || !Finished(d.Status))
}

func CheckProject(p mission.Project) error {
	if err := p.Validate(); err != nil {
		return fmt.Errorf("%w: %v", bus.ErrInvalid, err)
	}
	return nil
}

func MergeRepo(old, next mission.Repo) (mission.Repo, error) {
	if !mission.ValidSlug(next.Slug) {
		return old, fmt.Errorf("%w: repository slug must be 3–64 lowercase letters/digits/hyphens", bus.ErrInvalid)
	}
	out := old
	if out.Slug == "" {
		out.ID, out.Slug = "repo-"+next.Slug, next.Slug
	}
	if next.Tracker != "" {
		out.TrackerSettings = next.TrackerSettings
	}
	if next.Remote != "" {
		out.Remote = next.Remote
	}
	if next.Machine != "" {
		out.Machine = next.Machine
	}
	if out.Machine == mission.AnyMachine {
		out.Machine = ""
	}
	out.Bindings = maps.Clone(old.Bindings)
	if out.Bindings == nil {
		out.Bindings = map[string]string{}
	}
	maps.Copy(out.Bindings, next.Bindings)
	return out, nil
}

type repoSettings struct {
	mission.TrackerSettings
	Machine string `json:"machine,omitempty"`
}

func EncodeRepoSettings(r mission.Repo) (string, error) {
	b, err := json.Marshal(repoSettings{TrackerSettings: r.TrackerSettings, Machine: r.Machine})
	return string(b), err
}

func DecodeRepoSettings(text string, r *mission.Repo) error {
	var s repoSettings
	err := json.Unmarshal([]byte(text), &s)
	r.TrackerSettings, r.Machine = s.TrackerSettings, s.Machine
	return err
}
