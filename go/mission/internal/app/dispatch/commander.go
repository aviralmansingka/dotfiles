package dispatch

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type Tab struct {
	Spool   string
	Session string
}

type Cody interface {
	Hail(channel, cwd string) (Tab, error)
}

type Letter struct {
	Message bus.Message `json:"message"`
	Context string      `json:"context,omitempty"`
	Report  int64       `json:"report,omitempty"`
}

func post(file string, l Letter) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	draft := file + ".draft"
	if err = os.WriteFile(draft, b, 0o600); err != nil {
		return err
	}
	return os.Rename(draft, file)
}

type Tabs struct {
	Ledger    *ledger.Ledger
	Repos     func() ([]mission.Repo, error)
	Seats     *seat.Seats
	Commander seat.Commander
	Machine   string
}

func (t *Tabs) Hail(channel, cwd string) (Tab, error) {
	r, err := t.about(channel, expand(cwd))
	if err != nil {
		return Tab{}, err
	}
	project, session, err := t.Seats.Named(r)
	if err != nil {
		return Tab{}, err
	}
	if err = t.Seats.OpenCommander(t.Commander, session, project, r.Mission.Repo); err != nil {
		return Tab{}, err
	}
	return Tab{Spool: seat.Spool(t.Seats.Files.Root(), project), Session: seat.CommanderSession(t.Commander.Checkout(r.Mission.Repo), project)}, nil
}

func (t *Tabs) about(channel, cwd string) (mission.Record, error) {
	var r mission.Record
	if handle, ok := strings.CutPrefix(channel, "m/"); ok {
		if r, err := t.Ledger.Load(handle); err == nil {
			return r, nil
		}
		r.Mission.Repo, _, _ = strings.Cut(handle, "/")
		return r, nil
	}
	if r, ok, err := t.Seats.Chatting(channel); ok || err != nil {
		return r, err
	}
	repos, err := t.Repos()
	for _, repo := range repos {
		if cwd != "" && sameDir(repo.Bindings[t.Machine], cwd) {
			r.Mission.Repo = repo.Slug
		}
	}
	r.Mission.Repo = cmp.Or(r.Mission.Repo, filepath.Base(cwd))
	return r, err
}

func expand(cwd string) string {
	home, _ := os.UserHomeDir()
	if rest, ok := strings.CutPrefix(cwd, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return cmp.Or(cwd, home)
}

func sameDir(a, b string) bool {
	ra, ea := filepath.EvalSymlinks(a)
	rb, eb := filepath.EvalSymlinks(b)
	return a == b || ea == nil && eb == nil && ra == rb
}
