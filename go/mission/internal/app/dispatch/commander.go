package dispatch

import (
	"encoding/json"
	"os"
	"path/filepath"

	"mission.local/prototype/internal/app/chats"
	"mission.local/prototype/internal/app/seat"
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
	InChat  bool        `json:"in_chat,omitempty"`
	Memory  string      `json:"memory,omitempty"`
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
	chats.Chats
	Seats     *seat.Seats
	Commander seat.Commander
}

func (t *Tabs) Hail(channel, cwd string) (Tab, error) {
	r, err := t.About(channel, cwd)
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
