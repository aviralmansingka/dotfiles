package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/app/missionboard"
	"mission.local/prototype/internal/app/tasks"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ui/holotable"
)

type storeBeats struct{ store missionBus }

func (b storeBeats) Beat(run string, at time.Time) error {
	return b.store.Beat(context.Background(), run, at)
}

func (b storeBeats) LastBeat(run string) (time.Time, bool, error) {
	return b.store.LastBeat(context.Background(), run)
}

func holotableTasks(vault string, store missionBus) holotable.Option {
	st, err := storeOn(vault, store)
	if err != nil {
		return holotable.WithoutTasks("missions are unavailable: " + err.Error())
	}
	s := newApp(st, "mission holotable")
	s.Beats = storeBeats{store}
	return holotable.WithTasks(holotable.LedgerTasks{Source: &tasks.Source{Views: s.views(), Bus: store}})
}

func holotableMissions(vault string, store missionBus) []holotable.Option {
	st, err := storeOn(vault, store)
	if err != nil {
		return nil
	}
	s := newApp(st, "mission holotable")
	s.Beats = storeBeats{store}
	opts := []holotable.Option{
		holotable.WithMissions(holotable.LedgerMissions{Source: &missionboard.Source{Views: s.views(), Definer: s.definer(), Edits: s.proposals(), Bus: store, Beats: s.Beats, Outbox: store, Repos: store}}),
		holotable.WithMissionModels(missionModels(os.Getenv("MISSION_MODELS"))),
	}
	if repos, err := st.Repos(); err == nil {
		if cwd, err := os.Getwd(); err == nil {
			opts = append(opts, holotable.WithMissionRepo(repoAt(repos, mainCheckout(cwd))))
		}
	}
	return opts
}

func missionModels(spec string) map[string][]string {
	out := map[string][]string{}
	for _, part := range strings.Split(spec, ";") {
		harness, list, ok := strings.Cut(part, "=")
		if harness = strings.TrimSpace(harness); !ok || harness == "" {
			continue
		}
		for _, m := range strings.Split(list, ",") {
			if m = strings.TrimSpace(m); m != "" {
				out[harness] = append(out[harness], m)
			}
		}
	}
	return out
}

func mainCheckout(cwd string) string {
	common, err := gitworktree.Catalog{}.Common(cwd)
	if err != nil {
		return ""
	}
	return filepath.Dir(common)
}

func repoAt(repos []mission.Repo, checkout string) string {
	if checkout == "" {
		return ""
	}
	want := resolved(checkout)
	for _, r := range repos {
		for _, dir := range r.Bindings {
			if resolved(dir) == want {
				return r.Slug
			}
		}
	}
	for _, r := range repos {
		if r.Slug == filepath.Base(want) {
			return r.Slug
		}
	}
	return ""
}

func resolved(dir string) string {
	if p, err := filepath.EvalSymlinks(dir); err == nil {
		return p
	}
	return filepath.Clean(dir)
}
