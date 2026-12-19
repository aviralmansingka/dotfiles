package main

import (
	"os"
	"time"

	"mission.local/prototype/internal/adapters/checks"
	"mission.local/prototype/internal/adapters/github"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/linear"
	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/adapters/pisession"
	"mission.local/prototype/internal/adapters/rex"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
)

var beatInterval = 30 * time.Second

type hostCatalog struct{ gitworktree.Catalog }

func (hostCatalog) SessionHeader(file string) (mission.SessionHeader, error) {
	return pisession.Header(file)
}

type vaultStore struct{ *vaultfs.Store }

func (vaultStore) Write(path string, data []byte) error { return vaultfs.AtomicWrite(path, data) }

func (vaultStore) Markdown(v any, body string) ([]byte, error) { return vaultfs.Markdown(v, body) }

func (vaultStore) ParseMarkdown(data []byte, v any) (string, error) {
	return vaultfs.ParseMarkdown(data, v)
}

func loadApp(vault, writer string) (*missions.App, error) {
	store, e := vaultfs.Open(vault)
	if e != nil {
		return nil, e
	}
	return newApp(vaultStore{store}, writer), nil
}

func newApp(v missions.Vault, writer string) *missions.App {
	beats := &busBeats{}
	exe, _ := os.Executable()
	return &missions.App{
		Repo: v, Checks: checks.New(), Catalog: hostCatalog{}, Worktrees: gitworktree.Workspace{},
		Beats: beats, Rex: rex.CLI{}, Procs: osproc.Starter{}, Bus: beats.bus, Tracker: mirrorFor(v),
		Exe: exe, Terminal: terminal(), BeatEvery: beatInterval,
		Version: func() string { return versionSummary(rexVersionRead()) },
		Writer:  writer,
	}
}

func mirrorFor(v missions.Vault) func(mission.Repo) tracker.Mirror {
	return func(repo mission.Repo) tracker.Mirror {
		switch repo.Tracker {
		case "github":
			return &github.Tracker{Reader: v, Repo: repo.GitHubRepo}
		case "linear":
			return &linear.Tracker{Reader: v, Team: repo.LinearTeam, States: repo.LinearStates}
		}
		return nil
	}
}
