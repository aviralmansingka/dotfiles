package vaultfs

import (
	"os"

	"mission.local/prototype/internal/domain/mission"
)

func (s *Store) Repos() ([]mission.Repo, error) {
	p, e := s.Path()
	if e != nil {
		return nil, e
	}
	entries, e := os.ReadDir(p)
	if os.IsNotExist(e) {
		return []mission.Repo{}, nil
	}
	if e != nil {
		return nil, e
	}
	var out []mission.Repo
	for _, v := range entries {
		if !v.IsDir() || !mission.ValidSlug(v.Name()) {
			continue
		}
		r, e := s.Repo(v.Name())
		if e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) Repo(slug string) (mission.Repo, error) {
	var r mission.Repo
	p, e := s.Path(slug, "repository.md")
	if e != nil {
		return r, e
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return r, mission.Problem("repo_not_registered", "register %s with mission repo add first", slug)
	}
	r.Tracker = "vault"
	_, e = ParseMarkdown(b, &r)
	return r, e
}
