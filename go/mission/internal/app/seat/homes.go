package seat

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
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

func (s *Homes) projects() ([]mission.Project, error) {
	if s.Projects == nil {
		return nil, nil
	}
	return s.Projects()
}

func (s *Homes) Chatting(channel string) (r mission.Record, ok bool, err error) {
	projects, err := s.projects()
	if err != nil {
		return r, false, err
	}
	p, ok := bus.ChatProject(projects, channel)
	r.Mission.Repo = p.Repo
	if k, v, labelled := strings.Cut(p.Label, ":"); labelled {
		r.Mission.Labels = mission.Labels{k: v}
	}
	return r, ok, nil
}

func (s *Homes) project(r mission.Record) (name, id string, err error) {
	projects, err := s.projects()
	if err != nil {
		return "", "", err
	}
	name = mission.ProjectName(projects, r.Mission.Repo, r.Facets())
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

func (s *Homes) adopt(session, anchor string, floats []string) {
	for i, block := range floats {
		offset := floatBase + floatStep*float64(i%floatSteps)
		if _, e := s.Rex.Call("session.move_block", map[string]any{"session_id": session, "block_id": block, "anchor_block_id": anchor, "direction": "horizontal", "side": "after"}); e != nil {
			continue
		}
		v, e := s.Rex.Call("session.float_block", map[string]any{"session_id": session, "block_id": block, "bounds": map[string]any{"x": offset, "y": offset, "w": floatSize, "h": floatSize}})
		if e == nil {
			_, _ = s.Rex.Call("session.set_layer_state", map[string]any{"session_id": session, "layer_id": text(v["layer_id"]), "state": "minimized"})
		}
	}
}

func floatsLeftIn(view map[string]any, label string) []string {
	var out []string
	windows, _ := view["windows"].([]any)
	for _, w := range windows {
		wm, _ := w.(map[string]any)
		if text(wm["label"]) != label {
			continue
		}
		layers, _ := wm["layers"].([]any)
		for _, l := range layers {
			lm, _ := l.(map[string]any)
			blocks, _ := lm["blocks"].([]any)
			for _, b := range blocks {
				bm, _ := b.(map[string]any)
				if id := text(bm["block_id"]); id != "" && text(lm["kind"]) == "floating" {
					out = append(out, id)
				}
			}
		}
	}
	return out
}
