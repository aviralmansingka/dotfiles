package main

import (
	"context"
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
	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/define"
	"mission.local/prototype/internal/app/demo"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/app/verify"
	"mission.local/prototype/internal/app/views"
	"mission.local/prototype/internal/app/watch"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/proc"
	"mission.local/prototype/internal/ports/tracker"
)

var beatInterval = 30 * time.Second

type app struct {
	Store     *missionstore.Store
	Git       gitworktree.Catalog
	Worktrees gitworktree.Workspace
	Sessions  pisession.Headers
	Checks    mission.Checker
	Beats     bus.Heartbeats
	Bus       func() (bus.Store, error)
	Mirror    tracker.Mirror
	Tracker   func(mission.Repo) tracker.Mirror
	Rex       seat.Rex
	Procs     proc.Starter
	Exe       string
	Terminal  bool
	BeatEvery time.Duration
	Version   func() string
	Writer    string
}

func loadApp(vault, writer string) (*app, error) {
	b, e := openBus(context.Background())
	if e != nil {
		return nil, e
	}
	store, e := storeOn(vault, b)
	if e != nil {
		return nil, e
	}
	return newApp(store, writer), nil
}

func storeOn(vault string, b missionBus) (*missionstore.Store, error) {
	v, e := vaultfs.Open(vault)
	if e != nil {
		return nil, e
	}
	return &missionstore.Store{Files: v, Format: v, Edits: v, Runtime: b, Queue: b, Registry: b}, nil
}

func openLedger(vault, writer string) (review.Records, error) {
	s, e := loadApp(vault, writer)
	if e != nil {
		return nil, e
	}
	return s.ledger(), nil
}

func newApp(store *missionstore.Store, writer string) *app {
	beats := &busBeats{}
	exe, _ := os.Executable()
	return &app{
		Store: store, Checks: checks.New(), Beats: beats, Bus: beats.bus, Tracker: mirrorFor(store),
		Rex: rex.CLI{}, Procs: osproc.Starter{}, Exe: exe, Terminal: terminal(), BeatEvery: beatInterval,
		Version: func() string { return versionSummary(rexVersionRead()) },
		Writer:  writer,
	}
}

func (s *app) ledger() *ledger.Ledger {
	return &ledger.Ledger{Records: s.Store, Repos: s.Store, Files: s.Store, Outbox: s.Store, Checkouts: s.Git, Refs: s.Git,
		Mirror: s.Mirror, Tracker: s.Tracker, Bus: s.Bus, Writer: s.Writer}
}

func (s *app) worktree() *claims.Worktree {
	return &claims.Worktree{Ledger: s.ledger(), Repos: s.Store, Checkouts: s.Git, Refs: s.Git, Worktrees: s.Worktrees,
		Branches: s.Worktrees, Changes: s.Git, Files: s.Store, Host: s.Git}
}

func (s *app) claims() *claims.Claims {
	return &claims.Claims{Ledger: s.ledger(), Worktree: s.worktree(), Repos: s.Store, Checkouts: s.Git, Beats: s.Beats,
		Host: s.Git, Files: s.Store, Sessions: s.Sessions, Exe: s.Exe, Version: s.Version}
}

func (s *app) reports() *claims.Reports {
	return &claims.Reports{Ledger: s.ledger(), Files: s.Store}
}

func (s *app) seats() *seat.Seats {
	return &seat.Seats{Rex: s.Rex, Procs: s.Procs, Files: s.Store, Exe: s.Exe}
}

func (s *app) verifier() *verify.Verifier {
	return &verify.Verifier{Ledger: s.ledger(), Claims: s.claims(), Reports: s.reports(), Worktree: s.worktree(),
		Checks: s.Checks, Checkouts: s.Git, Refs: s.Git, Files: s.Store, Repos: s.Store, Identity: s.Git, Sorties: s.sorties()}
}

func (s *app) review() *review.Review {
	return &review.Review{Ledger: s.ledger(), Evidence: s.verifier(), Files: s.Store, Identity: s.Git}
}

func (s *app) asks() *review.Asks {
	return &review.Asks{Ledger: s.ledger(), Files: s.Store, Bus: s.Bus}
}

func (s *app) watcher() *watch.Watcher {
	return &watch.Watcher{Ledger: s.ledger(), Beats: s.Beats, Host: s.Git, Bus: s.Bus}
}

func (s *app) captains() *sortie.Captains {
	return &sortie.Captains{Ledger: s.ledger(), Worktree: s.worktree(), Seats: s.seats(), Files: s.Store, Repos: s.Store,
		Host: s.Git, Procs: s.Procs, Watcher: s.watcher(), Exe: s.Exe, BeatEvery: s.BeatEvery}
}

func (s *app) sorties() *sortie.Sorties {
	return &sortie.Sorties{Ledger: s.ledger(), Captains: s.captains(), Claims: s.claims(), Worktree: s.worktree(),
		Seats: s.seats(), Files: s.Store, Host: s.Git}
}

func (s *app) runs() *runs.Runs {
	return &runs.Runs{Ledger: s.ledger(), Claims: s.claims(), Reports: s.reports(), Worktree: s.worktree(),
		Completer: s.verifier(), Seats: s.seats(), Files: s.Store, Beats: s.Beats, Host: s.Git, Procs: s.Procs,
		Terminal: s.Terminal, BeatEvery: s.BeatEvery}
}

func (s *app) opener() *runs.Opener {
	return &runs.Opener{Ledger: s.ledger(), Claims: s.claims(), Seats: s.seats(), Files: s.Store, Host: s.Git}
}

func (s *app) agents() *runs.Agents {
	return &runs.Agents{Opener: s.opener(), Checkouts: s.Git, Refs: s.Git, Copies: s.Worktrees, Exe: s.Exe,
		Reseat: func(h string) error {
			_, e := s.captains().Seat(h, true)
			return e
		}, Dispatcher: func() bool { return osproc.UnitEnabled(runs.DispatchUnit) }}
}

func (s *app) views() *views.Views {
	return &views.Views{Ledger: s.ledger(), Claims: s.claims(), Asks: s.asks(), Repos: s.Store, Host: s.Git}
}

func (s *app) definer() *define.Definer {
	return &define.Definer{Ledger: s.ledger(), Records: s.Store, Definitions: s.Store, Files: s.Store, Format: s.Store}
}

func (s *app) seeder() *demo.Seeder {
	return &demo.Seeder{Ledger: s.ledger(), Repos: s.Store, Files: s.Store, Claims: s.claims(), Reports: s.reports(),
		Verifier: s.verifier()}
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
