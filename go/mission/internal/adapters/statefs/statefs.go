package statefs

import (
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

type Tree struct {
	Base string
}

func Open(v string) (*Tree, error) {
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
	return &Tree{Base: p}, nil
}

func (s *Tree) Root() string { return s.Base }

func (s *Tree) Path(parts ...string) (string, error) {
	base := filepath.Join(s.Base, "missions")
	p := filepath.Join(append([]string{base}, parts...)...)
	r, e := filepath.Rel(base, p)
	if e != nil || r == ".." || strings.HasPrefix(r, ".."+string(os.PathSeparator)) {
		return "", mission.Problem("invalid_path", "path escapes mission store")
	}
	cur := s.Base
	rel, _ := filepath.Rel(s.Base, p)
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

func (s *Tree) Dir(handle string) (string, error) {
	r, m, e := mission.SplitHandle(handle)
	if e != nil {
		return "", e
	}
	return s.Path(r, m)
}

func (s *Tree) EditPath(handle string) (string, error) {
	r, m, e := mission.SplitHandle(handle)
	if e != nil {
		return "", e
	}
	return s.Path(r, m, ".step-edit.yml")
}

func (s *Tree) Artifacts(claim mission.Claim) string {
	d, _ := s.Dir(claim.Handle)
	return ArtifactPath(d, claim.Attempt.Artifact)
}

func DefaultRoot() (string, error) {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "mission"), nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".local", "state", "mission"), nil
}
