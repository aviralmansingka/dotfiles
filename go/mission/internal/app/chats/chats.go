package chats

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/memory"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
)

type Chats struct {
	Ledger  *ledger.Ledger
	Repos   func() ([]mission.Repo, error)
	Machine string
	Memory  *memory.Keeper
	Homes   *seat.Homes
}

func (c Chats) Project(channel, cwd string) (string, error) {
	r, err := c.About(channel, cwd)
	if err != nil {
		return "", err
	}
	return c.Memory.Project(r)
}

func (c Chats) Recall(ctx context.Context, actor, channel, cwd string) (memory.Recalled, error) {
	project, err := c.Project(channel, cwd)
	if err != nil {
		return memory.Recalled{}, err
	}
	user, _, _ := strings.Cut(actor, "/")
	return c.Memory.Recall(ctx, user, project), nil
}

func (c Chats) About(channel, cwd string) (mission.Record, error) {
	cwd = expand(cwd)
	var r mission.Record
	if handle, ok := strings.CutPrefix(channel, "m/"); ok {
		if r, err := c.Ledger.Load(handle); err == nil {
			return r, nil
		}
		r.Mission.Repo, _, _ = strings.Cut(handle, "/")
		return r, nil
	}
	if r, ok, err := c.Homes.Chatting(channel); ok || err != nil {
		return r, err
	}
	repos, err := c.Repos()
	for _, repo := range repos {
		if cwd != "" && sameDir(repo.Bindings[c.Machine], cwd) {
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
