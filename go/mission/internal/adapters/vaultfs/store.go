package vaultfs

import (
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

type Store struct {
	Vault string
}

func Open(v string) (*Store, error) {
	if strings.HasPrefix(v, "~/") {
		h, _ := os.UserHomeDir()
		v = filepath.Join(h, v[2:])
	}
	p, e := filepath.Abs(v)
	if e != nil {
		return nil, e
	}
	p = filepath.Clean(p)
	if e = os.MkdirAll(p, 0700); e != nil {
		return nil, e
	}
	p, e = filepath.EvalSymlinks(p)
	if e != nil {
		return nil, e
	}
	return &Store{Vault: p}, nil
}

func (s *Store) VaultPath() string { return s.Vault }

func (s *Store) Path(parts ...string) (string, error) {
	base := filepath.Join(s.Vault, "6_missions")
	p := filepath.Join(append([]string{base}, parts...)...)
	r, e := filepath.Rel(base, p)
	if e != nil || r == ".." || strings.HasPrefix(r, ".."+string(os.PathSeparator)) {
		return "", mission.Problem("invalid_path", "path escapes mission store")
	}
	cur := s.Vault
	rel, _ := filepath.Rel(s.Vault, p)
	for _, c := range strings.Split(rel, string(os.PathSeparator)) {
		cur = filepath.Join(cur, c)
		st, e := os.Lstat(cur)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", mission.Problem("invalid_path", "symlink refused: %s", cur)
		}
	}
	return p, nil
}

func (s *Store) Dir(handle string) (string, error) {
	r, m, e := mission.SplitHandle(handle)
	if e != nil {
		return "", e
	}
	return s.Path(r, m)
}

func (s *Store) EditPath(handle string) (string, error) {
	r, m, e := mission.SplitHandle(handle)
	if e != nil {
		return "", e
	}
	return s.Path(r, m, ".step-edit.yml")
}

func (s *Store) Artifacts(claim mission.Claim) string {
	d, _ := s.Dir(claim.Handle)
	return ArtifactPath(d, claim.Attempt.Artifact)
}

func (s *Store) Read(handle string) (mission.Record, error) { return s.read(handle, false) }

func (s *Store) read(handle string, throughEdit bool) (mission.Record, error) {
	var r mission.Record
	if !throughEdit {
		p, pe := s.EditPath(handle)
		if pe != nil {
			return r, pe
		}
		if _, pe = os.Stat(p); pe == nil {
			return r, mission.Problem("edit_pending", "step edit was interrupted; replay it with mission define %s --file BRIEF", handle)
		} else if !os.IsNotExist(pe) {
			return r, pe
		}
	}
	d, e := s.Dir(handle)
	if e != nil {
		return r, e
	}
	b, e := os.ReadFile(filepath.Join(d, "mission.md"))
	if e != nil {
		return r, mission.Problem("not_found", "mission %s not found", handle)
	}
	r.DefinitionHash = mission.Digest(b)
	body, e := ParseMarkdown(b, &r.Mission)
	if e != nil {
		return r, e
	}
	r.Mission.Body = body
	mission.NormalizeMission(&r.Mission)
	r.Handle = handle
	b, e = os.ReadFile(filepath.Join(d, "state.md"))
	if e != nil {
		return r, e
	}
	_, e = ParseMarkdown(b, &r.State)
	if e != nil {
		return r, e
	}
	mission.MigrateState(r.Mission, &r.State)
	return r, nil
}

func (s *Store) List() ([]mission.Record, error) {
	repos, e := s.Repos()
	if e != nil {
		return nil, e
	}
	out := []mission.Record{}
	for _, repo := range repos {
		rows, e := s.listRepo(repo.Slug)
		if e != nil {
			return nil, e
		}
		out = append(out, rows...)
	}
	return out, nil
}

func (s *Store) listRepo(slug string) ([]mission.Record, error) {
	p, e := s.Path(slug)
	if e != nil {
		return nil, e
	}
	ents, e := os.ReadDir(p)
	if e != nil {
		return nil, e
	}
	var out []mission.Record
	for _, v := range ents {
		if !v.IsDir() || !mission.ValidSlug(v.Name()) {
			continue
		}
		r, e := s.Read(slug + "/" + v.Name())
		if e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, nil
}
