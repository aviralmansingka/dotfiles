package seat

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

type Homes struct {
	Rex      Rex
	Projects func() ([]mission.Project, error)
}

func (s *Homes) Home(r mission.Record, at *mission.Seat) (string, error) {
	if at != nil && at.Block != "" {
		if id, e := s.holding(at.Block); e != nil || id != "" {
			return id, e
		}
	}
	return s.Project(r)
}

func (s *Homes) Project(r mission.Record) (string, error) {
	var projects []mission.Project
	if s.Projects != nil {
		var e error
		if projects, e = s.Projects(); e != nil {
			return "", e
		}
	}
	name := mission.ProjectName(projects, r.Mission.Repo, r.Mission.Labels)
	if id, e := s.labelled(name); e != nil || id != "" {
		return id, e
	}
	if _, e := s.Rex.Call("session.create", map[string]any{"label": name}); e != nil {
		return "", rexProblem("session.create", e)
	}
	id, e := s.labelled(name)
	if e == nil && id == "" {
		e = mission.Problem("rex_error", "rex created session %q but does not list it", name)
	}
	return id, e
}

func (s *Homes) labelled(name string) (string, error) {
	v, e := s.Rex.Call("session.list", map[string]any{})
	if e != nil {
		return "", rexProblem("session.list", e)
	}
	list, _ := v["sessions"].([]any)
	for _, item := range list {
		m, _ := item.(map[string]any)
		if id := text(m["session_id"]); id != "" && strings.EqualFold(text(m["label"]), name) {
			return id, nil
		}
	}
	return "", nil
}

func (s *Homes) Seated(at *mission.Seat) bool {
	id, e := s.holding(at.Block)
	return e == nil && id != ""
}

func (s *Homes) holding(block string) (string, error) {
	v, e := s.Rex.Call("target.resolve", map[string]any{"kinds": []any{"session"}, "queries": []any{block}})
	if e != nil {
		return "", rexProblem("target.resolve", e)
	}
	results, _ := v["results"].([]any)
	if len(results) != 1 {
		return "", nil
	}
	r, _ := results[0].(map[string]any)
	t, _ := r["target"].(map[string]any)
	return text(t["session_id"]), nil
}
