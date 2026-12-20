package missions

import "mission.local/prototype/internal/domain/mission"

type commitStore interface {
	Save(r *mission.Record, writer string) error
}

func (s *App) save(r *mission.Record) error { return s.Records.(commitStore).Save(r, "mission") }

func (s *App) mutate(handle string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.Update(handle, fn)
}

func (s *App) path(parts ...string) (string, error)   { return s.Files.Path(parts...) }
func (s *App) dir(handle string) (string, error)      { return s.Files.Dir(handle) }
func (s *App) editPath(handle string) (string, error) { return s.Definitions.EditPath(handle) }
func (s *App) Artifacts(c mission.Claim) string       { return s.Files.Artifacts(c) }

func (s *App) addRepo(slug, checkout, remote string) (mission.Repo, error) {
	return s.Repos.AddRepo(slug, checkout, remote)
}

func (s *App) checkpoint(h, id, decision, note, actor string, revision int) (mission.Record, error) {
	out, e := s.decide(decisionRequest{Handle: h, ID: id, Decision: mission.Ruling(decision), Note: note, Actor: actor, Revision: revision})
	return out.Record, e
}

type stepDef struct{ Step mission.Step }

func (s *App) steps(h string) ([]stepDef, error) {
	r, e := s.Load(h)
	out := []stepDef{}
	for _, st := range r.Mission.Steps {
		out = append(out, stepDef{st})
	}
	return out, e
}

func (s *App) step(h, id string) (stepDef, error) {
	r, e := s.Load(h)
	if e != nil {
		return stepDef{}, e
	}
	i, e := r.Mission.StepIndex(id)
	if e != nil {
		return stepDef{}, e
	}
	return stepDef{r.Mission.Steps[i]}, nil
}
