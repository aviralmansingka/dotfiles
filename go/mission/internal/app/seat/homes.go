package seat

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

type Homes struct {
	Rex      Rex
	Projects func() ([]mission.Project, error)
	Opening  func(session, project, repo string) error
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
	_, id, e := s.Named(r)
	return id, e
}

func (s *Homes) Named(r mission.Record) (name, id string, err error) {
	if name, id, err = s.project(r); err != nil || id != "" {
		return name, id, err
	}
	if _, err = s.Rex.Call("session.create", map[string]any{"label": name}); err != nil {
		return "", "", rexProblem("session.create", err)
	}
	if id, err = s.labelled(name); err != nil {
		return "", "", err
	}
	if id == "" {
		return "", "", mission.Problem("rex_error", "rex created session %q but does not list it", name)
	}
	if s.Opening != nil {
		err = s.Opening(id, name, r.Mission.Repo)
	}
	return name, id, err
}

func (s *Homes) Opened(r mission.Record) (string, error) {
	_, id, e := s.project(r)
	return id, e
}

func (s *Homes) project(r mission.Record) (name, id string, err error) {
	var projects []mission.Project
	if s.Projects != nil {
		if projects, err = s.Projects(); err != nil {
			return "", "", err
		}
	}
	name = mission.ProjectName(projects, r.Mission.Repo, r.Mission.Labels)
	id, err = s.labelled(name)
	return name, id, err
}

func (s *Homes) Refocus(session string, view map[string]any) error {
	window := text(view["active_window_id"])
	if window == "" {
		return nil
	}
	if _, e := s.Rex.Call("session.focus_window", map[string]any{"session_id": session, "window_id": window}); e != nil {
		return rexProblem("session.focus_window", e)
	}
	return nil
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

func (s *Homes) ClosePane(session, block string) error {
	if _, e := s.Rex.Call("block.close", map[string]any{"session_id": session, "block_id": block}); e != nil {
		return rexProblem("block.close", e)
	}
	return nil
}
