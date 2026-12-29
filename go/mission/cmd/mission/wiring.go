package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"mission.local/prototype/internal/adapters/checks"
	"mission.local/prototype/internal/adapters/ghpulls"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/adapters/pisession"
	"mission.local/prototype/internal/adapters/rex"
	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/chats"
	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/define"
	"mission.local/prototype/internal/app/demo"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/memory"
	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/app/proposals"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/app/ship"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/app/steer"
	"mission.local/prototype/internal/app/verify"
	"mission.local/prototype/internal/app/views"
	"mission.local/prototype/internal/app/watch"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/proc"
	"mission.local/prototype/internal/ports/pulls"
)

var beatInterval = 30 * time.Second

type app struct {
	Store      *missionstore.Store
	Git        gitworktree.Catalog
	Worktrees  gitworktree.Workspace
	Sessions   pisession.Headers
	Checks     mission.Checker
	Beats      bus.Heartbeats
	Bus        func() (bus.Store, error)
	Tracked    func(mission.Repo) bool
	Push       func(string) error
	Rex        seat.Rex
	Procs      proc.Starter
	Exe        string
	Terminal   bool
	BeatEvery  time.Duration
	Version    func() string
	Writer     string
	Projects   missions.Projects
	Pulls      pulls.Reader
	Notes      bus.Memory
	Dispatches func() bool
	First      func(session, window string) error
	Rename     func(kind, session, id, label string) error
	Settle     time.Duration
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
	a := newApp(store, writer)
	a.Projects, a.Notes = b, b
	return a, nil
}

func storeOn(vault string, b missionBus) (*missionstore.Store, error) {
	v, e := statefs.Open(vault)
	if e != nil {
		return nil, e
	}
	return &missionstore.Store{Files: v, Format: v, Edits: v, Runtime: b, Queue: b, Registry: b, Blobs: b,
		Report: func(err error) { fmt.Fprintln(os.Stderr, "mission:", err) }}, nil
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
	a := &app{
		Store: store, Checks: checks.New(), Beats: beats, Bus: beats.bus, Tracked: tracked,
		Rex: rex.CLI{}, Procs: osproc.Starter{}, Exe: exe, Terminal: terminal(), BeatEvery: beatInterval,
		Version: func() string { return versionSummary(rexVersionRead()) },
		Writer:  writer, Dispatches: func() bool { return osproc.UnitEnabled(runs.DispatchUnit) },
		First: func(session, window string) error {
			_, e := rex.CLI{}.Run("window", "move", "-s", session, window, "--index", "1")
			return e
		},
		Settle: 10 * time.Second,
		Rename: func(kind, session, id, label string) error {
			_, e := rex.CLI{}.Run(kind, "rename", "-s", session, id, label)
			return e
		},
	}
	a.Push = a.push
	return a
}

func (s *app) ledger() *ledger.Ledger {
	return &ledger.Ledger{Records: s.Store, Repos: s.Store, Files: s.Store, Outbox: s.Store, Checkouts: s.Git, Refs: s.Git,
		Tracked: s.Tracked, Push: s.Push, Bus: s.Bus, Projects: s.projects, Writer: s.Writer}
}

func (s *app) worktree() *claims.Worktree {
	return &claims.Worktree{Ledger: s.ledger(), Repos: s.Store, Checkouts: s.Git, Refs: s.Git, Worktrees: s.Worktrees,
		Branches: s.Worktrees, Changes: s.Git, Files: s.Store, Host: s.Git}
}

func (s *app) claims() *claims.Claims {
	return &claims.Claims{Ledger: s.ledger(), Worktree: s.worktree(), Repos: s.Store, Checkouts: s.Git, Beats: s.Beats,
		Host: s.Git, Files: s.Store, Sessions: s.Sessions, Exe: s.Exe, Version: s.Version, Rules: s.standingRules()}
}

func (s *app) reports() *claims.Reports {
	return &claims.Reports{Ledger: s.ledger(), Files: s.Store}
}

func (s *app) seats() *seat.Seats {
	seats := &seat.Seats{Homes: seat.Homes{Rex: s.Rex, Projects: s.projects}, Procs: s.Procs, Files: s.Store, Exe: s.Exe}
	seats.Opening = func(session, project, repo string) error {
		if !s.Dispatches() {
			return nil
		}
		return seats.OpenCommander(s.commander(), session, project, repo)
	}
	return seats
}

func (s *app) commander() seat.Commander {
	return seat.Commander{First: s.First, Rename: s.Rename, Settle: s.Settle, Checkout: func(slug string) string {
		if repo, e := s.Store.Repo(slug); e == nil {
			if cwd, e := s.worktree().CheckoutDir(repo, ""); e == nil {
				return cwd
			}
		}
		home, _ := os.UserHomeDir()
		return home
	}}
}

func (s *app) projects() ([]mission.Project, error) {
	if s.Projects == nil {
		return nil, nil
	}
	return s.Projects.MissionProjects(context.Background())
}

func (s *app) memory() *memory.Keeper {
	return &memory.Keeper{Notes: s.Notes, Projects: s.projects, User: ledger.User}
}

func (s *app) standingRules() func(mission.Record) string {
	if s.Notes == nil {
		return nil
	}
	return s.memory().Crew
}

func (s *app) chats() chats.Chats {
	return chats.Chats{Ledger: s.ledger(), Repos: s.Store.Repos, Machine: s.Git.Machine(), Memory: s.memory(), Homes: &s.seats().Homes}
}

func (s *app) verifier() *verify.Verifier {
	return &verify.Verifier{Ledger: s.ledger(), Claims: s.claims(), Reports: s.reports(), Worktree: s.worktree(),
		Checks: s.Checks, Checkouts: s.Git, Refs: s.Git, Files: s.Store, Repos: s.Store, Identity: s.Git, Sorties: s.sorties(), Shipper: s.shipper()}
}

func (s *app) review() *review.Review {
	return &review.Review{Ledger: s.ledger(), Evidence: s.verifier(), Files: s.Store, Identity: s.Git, Shipper: s.shipper()}
}

func (s *app) shipper() *ship.Shipper {
	return &ship.Shipper{Ledger: s.ledger(), Branches: s.Git, Publisher: s.Worktrees, Pulls: ghpulls.CLI{}, Host: s.Git}
}

func (s *app) asks() *review.Asks {
	return &review.Asks{Ledger: s.ledger(), Files: s.Store, Bus: s.Bus, Projects: s.projects}
}

func (s *app) watcher() *watch.Watcher {
	return &watch.Watcher{Ledger: s.ledger(), Beats: s.Beats, Host: s.Git, Bus: s.Bus}
}

func (s *app) captains() *sortie.Captains {
	return &sortie.Captains{Ledger: s.ledger(), Worktree: s.worktree(), Seats: s.seats(), Files: s.Store, Repos: s.Store,
		Host: s.Git, Procs: s.Procs, Watcher: s.watcher(), Beats: s.Beats, Bus: s.Bus, Rules: s.standingRules(), Exe: s.Exe, BeatEvery: s.BeatEvery}
}

func (s *app) sorties() *sortie.Sorties {
	return &sortie.Sorties{Ledger: s.ledger(), Captains: s.captains(), Claims: s.claims(), Worktree: s.worktree(),
		Seats: s.seats(), Files: s.Store, Host: s.Git}
}

func (s *app) parking() sortie.Parking { return sortie.Parking{Sorties: s.sorties()} }

func (s *app) lookout() *sortie.Lookout {
	return &sortie.Lookout{Recovery: sortie.Recovery{Sorties: s.sorties()}, Beats: s.Beats, Bus: s.Bus}
}

func (s *app) checkups(every time.Duration) *sortie.Checkups {
	return &sortie.Checkups{Recovery: sortie.Recovery{Sorties: s.sorties()}, Every: every}
}

func (s *app) runs() *runs.Runs {
	return &runs.Runs{Ledger: s.ledger(), Claims: s.claims(), Reports: s.reports(), Worktree: s.worktree(),
		Completer: s.verifier(), Seats: s.seats(), Files: s.Store, Beats: s.Beats, Host: s.Git, Procs: s.Procs,
		Terminal: s.Terminal, BeatEvery: s.BeatEvery}
}

func (s *app) steerer(store bus.Store) *steer.Steerer {
	return &steer.Steerer{Ledger: s.ledger(), Store: store, Sorties: *s.sorties(), Runs: *s.runs(), Review: s.review(), Projects: s.projects}
}

func (s *app) opener() *runs.Opener {
	return &runs.Opener{Ledger: s.ledger(), Claims: s.claims(), Seats: s.seats(), Files: s.Store, Host: s.Git}
}

func (s *app) agents() *runs.Agents {
	return &runs.Agents{Opener: s.opener(), Checkouts: s.Git, Refs: s.Git, Copies: s.Worktrees, Exe: s.Exe,
		Reseat: func(h string) error {
			_, e := s.captains().Seat(h, true)
			return e
		}, CaptainArgv: s.captains().Argv, Dispatcher: s.Dispatches}
}

func (s *app) views() *views.Views {
	return &views.Views{Ledger: s.ledger(), Claims: s.claims(), Asks: s.asks(), Repos: s.Store, Host: s.Git}
}

func (s *app) definer() *define.Definer {
	return &define.Definer{Ledger: s.ledger(), Records: s.Store, Definitions: s.Store, Files: s.Store, Format: s.Store}
}

func (s *app) proposals() *proposals.Proposals {
	return &proposals.Proposals{Definer: s.definer(), Bus: s.Bus}
}

func (s *app) seeder() *demo.Seeder {
	return &demo.Seeder{Ledger: s.ledger(), Repos: s.Store, Files: s.Store, Claims: s.claims(), Reports: s.reports(),
		Verifier: s.verifier()}
}
