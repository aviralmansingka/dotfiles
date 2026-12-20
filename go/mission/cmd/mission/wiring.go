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

func loadApp(vault, writer string) (*missions.App, error) {
	store, e := vaultfs.Open(vault)
	if e != nil {
		return nil, e
	}
	return newApp(store, writer), nil
}

func newApp(store *vaultfs.Store, writer string) *missions.App {
	beats := &busBeats{}
	exe, _ := os.Executable()
	git, worktrees := gitworktree.Catalog{}, gitworktree.Workspace{}
	return &missions.App{
		Records: store, Repos: store, Files: store, Definitions: store, Format: store, Outbox: store,
		Checkouts: git, Refs: git, Changes: git, Host: git, Identity: git, Sessions: pisession.Headers{},
		Worktrees: worktrees, Branches: worktrees,
		Checks: checks.New(), Beats: beats, Rex: rex.CLI{}, Procs: osproc.Starter{}, Bus: beats.bus, Tracker: mirrorFor(store),
		Exe: exe, Terminal: terminal(), BeatEvery: beatInterval,
		Version: func() string { return versionSummary(rexVersionRead()) },
		Writer:  writer,
	}
}

func mirrorFor(v mission.Reader) func(mission.Repo) tracker.Mirror {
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
