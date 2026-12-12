package vaultfs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

type Store struct {
	Vault   string
	LockDir string
}

type Option func(*Store)

func WithLockDir(d string) Option { return func(s *Store) { s.LockDir = d } }

func Open(v string, opts ...Option) (*Store, error) {
	return open(v, true, opts...)
}

func OpenReader(v string) (*Store, error) {
	return open(v, false)
}

func open(v string, create bool, opts ...Option) (*Store, error) {
	if strings.HasPrefix(v, "~/") {
		h, _ := os.UserHomeDir()
		v = filepath.Join(h, v[2:])
	}
	p, e := filepath.Abs(v)
	if e != nil {
		return nil, e
	}
	if create {
		if e = os.MkdirAll(p, 0700); e != nil {
			return nil, e
		}
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	} else if create || !os.IsNotExist(err) {
		return nil, err
	}
	s := &Store{Vault: p}
	for _, opt := range opts {
		opt(s)
	}
	return s, nil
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
	return platform.ArtifactPath(d, claim.Attempt.Artifact)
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
	body, e := platform.ParseMarkdown(b, &r.Mission)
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
	_, e = platform.ParseMarkdown(b, &r.State)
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
	slugs, e := s.slugs(slug)
	if e != nil {
		return nil, e
	}
	var out []mission.Record
	for _, name := range slugs {
		r, e := s.Read(slug + "/" + name)
		if e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) Create(m mission.Mission) (mission.Record, error) {
	return s.CreateQueued(m, nil)
}

func (s *Store) CreateQueued(m mission.Mission, events []mission.PendingSync) (mission.Record, error) {
	var rec mission.Record
	e := s.locked(func() error {
		h := m.Repo + "/" + m.Slug
		d, e := s.Dir(h)
		if e != nil {
			return e
		}
		if _, e = os.Stat(filepath.Join(d, "mission.md")); e == nil {
			return mission.Problem("exists", "mission %s already exists; inspect it instead of overwriting", h)
		}
		b, e := platform.Markdown(m, m.Body)
		if e != nil {
			return e
		}
		st := mission.StateFor(m, mission.Digest(b))
		st.Outbox = events
		rec = mission.Record{Handle: h, Mission: m, State: st, DefinitionHash: st.SpecHash}
		stage, e := os.MkdirTemp(filepath.Dir(d), ".mission-create-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(stage)
		if e = platform.AtomicWrite(filepath.Join(stage, "mission.md"), b); e != nil {
			return e
		}
		sb, e := platform.Markdown(st, stateBody(rec))
		if e != nil {
			return e
		}
		if e = platform.AtomicWrite(filepath.Join(stage, "state.md"), sb); e != nil {
			return e
		}
		return os.Rename(stage, d)
	})
	return rec, e
}

func (s *Store) Update(handle, writer string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.update(handle, writer, false, fn)
}

func (s *Store) UpdatePending(handle, writer string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.update(handle, writer, true, fn)
}

func (s *Store) update(handle, writer string, throughEdit bool, fn func(*mission.Record) error) (mission.Record, error) {
	var r mission.Record
	e := s.locked(func() error {
		var e error
		r, e = s.read(handle, throughEdit)
		if e != nil {
			return e
		}
		if e = fn(&r); e != nil {
			if errors.Is(e, mission.ErrNoWrite) {
				return nil
			}
			return e
		}
		r.State.Revision++
		return s.saveFrom(&r, r.State.Revision-1, writer)
	})
	return r, e
}

func (s *Store) JournalSizes() (map[string]int64, error) {
	sizes := make(map[string]int64)
	repos, err := s.slugs()
	if os.IsNotExist(err) {
		return sizes, nil
	}
	if err != nil {
		return nil, err
	}
	for _, repo := range repos {
		slugs, err := s.slugs(repo)
		if err != nil {
			return nil, err
		}
		for _, slug := range slugs {
			path, err := s.Path(repo, slug, "journal.jsonl")
			if err != nil {
				return nil, err
			}
			info, err := os.Stat(path)
			if os.IsNotExist(err) {
				sizes[repo+"/"+slug] = 0
			} else if err != nil {
				return nil, err
			} else {
				sizes[repo+"/"+slug] = info.Size()
			}
		}
	}
	return sizes, nil
}

type journalEntry struct {
	At       string `json:"at"`
	Base     int    `json:"base_revision"`
	Revision int    `json:"revision"`
	Writer   string `json:"writer"`
	Attempts int    `json:"attempts"`
	Result   string `json:"result"`
}

func (s *Store) journal(r *mission.Record, base int, writer, result string) {
	p, e := s.Path(r.Mission.Repo, r.Mission.Slug, "journal.jsonl")
	if e != nil {
		return
	}
	b, e := json.Marshal(journalEntry{At: mission.Now(), Base: base, Revision: r.State.Revision, Writer: writer, Attempts: len(r.State.Attempts), Result: result})
	if e != nil {
		return
	}
	f, e := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func (s *Store) Save(r *mission.Record, writer string) error {
	return s.saveFrom(r, r.State.Revision-1, writer)
}

func (s *Store) saveFrom(r *mission.Record, base int, writer string) (err error) {
	d, e := s.Dir(r.Handle)
	if e != nil {
		return e
	}
	sp := filepath.Join(d, "state.md")
	if onDisk, e := os.ReadFile(sp); e == nil {
		var disk mission.State
		if _, pe := platform.ParseMarkdown(onDisk, &disk); pe != nil {
			return mission.Problem("invalid_note", "state.md cannot be read for the revision check: %v", pe)
		}
		if disk.Revision != base {
			s.journal(r, base, writer, "refused")
			return mission.Problem("revision_conflict", "the ledger moved to revision %d after this record was read at revision %d; reload and retry", disk.Revision, base)
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	r.State.Schema = mission.StateSchema
	b, e := platform.Markdown(r.State, stateBody(*r))
	if e != nil {
		return e
	}
	if e = platform.AtomicWrite(sp, b); e != nil {
		return e
	}
	defer func() {
		var de *mission.DomainError
		if err != nil && (!errors.As(err, &de) || de.Code != "projection_failed") {
			err = mission.Problem("projection_failed", "state committed; projection failed: %v", err)
		}
	}()
	s.journal(r, base, writer, "saved")
	for _, a := range r.State.Attempts {
		p, e := s.Path(r.Mission.Repo, r.Mission.Slug, "attempts", fmt.Sprintf("%03d.md", a.Sequence))
		if e != nil {
			return e
		}
		body := "# " + a.Step + " · " + a.Agent + "\n\n## Assigned brief\n" + a.Brief + "\n\n## Evidence\nOutput: `" + a.Artifact + "`\n"
		for _, p := range a.Progress {
			body += "\n## " + p.At + " · " + p.Status + "\n" + p.Summary + "\n"
			if p.Next != "" {
				body += "\nNext: " + p.Next + "\n"
			}
			if p.Blocker != "" {
				body += "\nBlocker: " + p.Blocker + "\n"
			}
			for _, evidence := range p.Evidence {
				body += "\n- `" + evidence.Path + "` (`" + evidence.Hash + "`)\n"
			}
		}
		for _, v := range a.Verifications {
			body += "\n## Verification " + v.ID + "\n" + mission.VerificationSummary(v) + "\nSubject: `" + v.SubjectHash + "`\n"
			for _, c := range v.Results {
				for _, ev := range c.Evidence {
					body += "- " + c.Check + ": `" + ev.Path + "` (`" + ev.Hash + "`)\n"
				}
			}
		}
		body += "\nLifecycle events are also projected beside this note."
		b, e := platform.Markdown(a, body)
		if e != nil {
			return e
		}
		if e = platform.AtomicWrite(p, b); e != nil {
			return mission.Problem("projection_failed", "state committed; attempt projection failed: %v; replay it with mission define %s --file BRIEF", e, r.Handle)
		}
		var events bytes.Buffer
		enc := json.NewEncoder(&events)
		for _, ev := range a.Events {
			if e = enc.Encode(ev); e != nil {
				return e
			}
		}
		ep, e := s.Path(r.Mission.Repo, r.Mission.Slug, "attempts", fmt.Sprintf("%03d.events.jsonl", a.Sequence))
		if e != nil {
			return e
		}
		if e = platform.AtomicWrite(ep, events.Bytes()); e != nil {
			return mission.Problem("projection_failed", "state committed; event projection failed: %v", e)
		}
	}
	return nil
}

func stateBody(r mission.Record) string {
	b := "# " + r.Mission.Title + "\n\n## Progress\n"
	for _, st := range r.Mission.Steps {
		ss := r.State.Steps[st.ID]
		b += "- " + st.ID + " · " + ss.Status + " · " + st.Title + "\n"
	}
	if len(r.State.Attempts) > 0 {
		a := r.State.Attempts[len(r.State.Attempts)-1]
		if len(a.Progress) > 0 {
			p := a.Progress[len(a.Progress)-1]
			b += "\n## Latest report · " + p.Status + "\n" + p.Summary + "\n"
			if p.Next != "" {
				b += "\nNext: " + p.Next + "\n"
			}
			if p.Blocker != "" {
				b += "\nBlocker: " + p.Blocker + "\n"
			}
		}
	}
	if r.State.Pending != "" {
		for _, c := range r.Mission.Checkpoints {
			if c.ID == r.State.Pending {
				b += "\n## Human checkpoint " + c.ID + "\n" + c.Question + "\n"
			}
		}
	}
	return b + "\n## Brief\n[[./mission|Mission brief]]\n"
}

func StateBody(r mission.Record) string { return stateBody(r) }

func (s *Store) locked(fn func() error) error {
	return s.lockedKey(s.Vault, fn)
}

func (s *Store) lockedKey(key string, fn func() error) error {
	d := s.LockDir
	if d == "" {
		d = filepath.Join(os.TempDir(), "mission-cli-locks")
	}
	if e := os.MkdirAll(d, 0700); e != nil {
		return e
	}
	p := filepath.Join(d, strings.TrimPrefix(mission.Digest([]byte(key)), "sha256:")+".lock")
	f, e := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}
