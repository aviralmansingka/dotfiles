package vaultfs

import (
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func (s *Store) AddRepo(slug, checkout, remote string, settings ...mission.TrackerSettings) (mission.Repo, error) {
	var r mission.Repo
	if !mission.ValidSlug(slug) {
		return r, mission.Problem("invalid_slug", "repository slug must be 3–64 lowercase letters/digits/hyphens")
	}
	c, e := filepath.Abs(checkout)
	if e != nil {
		return r, e
	}
	c, e = filepath.EvalSymlinks(c)
	if e != nil {
		return r, e
	}
	st, e := os.Stat(c)
	if e != nil || !st.IsDir() {
		return r, mission.Problem("invalid_checkout", "checkout must be an existing directory")
	}
	err := s.locked(func() error {
		p, e := s.Path(slug, "repository.md")
		if e != nil {
			return e
		}
		r.Tracker = "vault"
		b, e := os.ReadFile(p)
		registered := e == nil
		if registered {
			if _, e = platform.ParseMarkdown(b, &r); e != nil {
				return e
			}
			if r.Bindings == nil {
				r.Bindings = map[string]string{}
			}
		} else if !os.IsNotExist(e) {
			return e
		} else {
			r.ID, r.Slug, r.Bindings = "repo-"+slug, slug, map[string]string{}
		}
		if len(settings) > 0 && settings[0].Tracker != "" {
			next := settings[0]
			if registered && (r.Tracker != next.Tracker || r.GitHubRepo != next.GitHubRepo || r.LinearTeam != next.LinearTeam) {
				rows, err := s.listRepo(slug)
				if err != nil {
					return err
				}
				var handles []string
				for _, row := range rows {
					if row.State.Ticket != nil || len(row.State.Outbox) != 0 {
						handles = append(handles, row.Handle)
					}
				}
				if len(handles) > 0 {
					return mission.Problem("tracker_in_use", "cannot switch tracker: tickets or pending writes for %s", strings.Join(handles, ", "))
				}
			}
			r.TrackerSettings = next
		}
		r.Bindings[platform.Machine()] = c
		if remote != "" {
			r.Remote = remote
		}
		b, e = platform.Markdown(r, "# "+slug+"\n\nRepository registration for local mission execution. Checkout bindings are machine-specific.")
		if e != nil {
			return e
		}
		return platform.AtomicWrite(p, b)
	})
	return r, err
}

func (s *Store) slugs(parts ...string) ([]string, error) {
	p, e := s.Path(parts...)
	if e != nil {
		return nil, e
	}
	entries, e := os.ReadDir(p)
	if e != nil {
		return nil, e
	}
	var out []string
	for _, v := range entries {
		if v.IsDir() && mission.ValidSlug(v.Name()) {
			out = append(out, v.Name())
		}
	}
	return out, nil
}

func (s *Store) Repos() ([]mission.Repo, error) {
	slugs, e := s.slugs()
	if os.IsNotExist(e) {
		return []mission.Repo{}, nil
	}
	if e != nil {
		return nil, e
	}
	var out []mission.Repo
	for _, slug := range slugs {
		r, e := s.Repo(slug)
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
	_, e = platform.ParseMarkdown(b, &r)
	return r, e
}
