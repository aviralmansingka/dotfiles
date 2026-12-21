package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mission.local/prototype/internal/adapters/osproc"
	dispatchapp "mission.local/prototype/internal/app/dispatch"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/grant"
)

const dispatchHelp = `Cold wake (the same bus store):
  mission dispatch [--once [--drain]] [--config FILE]
      Answer mentions of agents that have no live session: for each unread tag
      of an agent by a person, start or resume a headless harness session for
      that agent and thread, react 👀, show typing, and post its stdout as the
      reply. Jobs for one agent in one thread run in order; threads run in
      parallel up to concurrency. After the last try it posts
      "<actor> couldn't start: <reason>". --once exits when no job is open;
      with --drain, when none is queued and this process runs none, so
      parallel dispatchers each stop after their own jobs.
      MISSION_DISPATCH_RUNNER is a command that runs each harness argv
      elsewhere (a sandbox): it reads harness state from the tarball at
      $MISSION_DISPATCH_STATE_IN, if any, and writes the new state to
      $MISSION_DISPATCH_STATE_OUT; the bus keeps it per actor and thread.
      Config: $MISSION_DISPATCH_CONFIG or $XDG_CONFIG_HOME/mission/dispatch.yaml;
      MISSION_DISPATCH_HARNESS, MISSION_DISPATCH_MODEL and MISSION_DISPATCH_CWD
      override it. Model keys come from the environment, never the config.
      Per actor, prompt_file (relative to the config) opens a fresh session's
      brief with that persona; harness: elsewhere leaves the actor's tags
      queued for another dispatcher, and claim: [PATTERN...] limits this one
      to those actors and registers the ones it names without a glob, so
      they can be tagged before they ever post.
      With MISSION_GITHUB_APP_ID, MISSION_GITHUB_INSTALLATION_ID and
      MISSION_GITHUB_APP_PRIVATE_KEY set, each turn gets a GitHub App
      installation token (GH_TOKEN) for the repos the config's github: section
      gives its channel (repos, channels: {PATTERN: [REPO...]}, permissions);
      the harness never sees the App's key. With MISSION_LINEAR_CLIENT_ID,
      MISSION_LINEAR_CLIENT_SECRET, MISSION_LINEAR_STATE_KEY and the
      MISSION_LINEAR_REFRESH_TOKEN mission linear login printed, each turn gets
      a Linear access token (LINEAR_API_KEY); the rotating refresh token stays
      sealed in the bus database.
      Each turn's token usage is read from the harness transcript (in the
      sandbox's state tarball for a runner) and recorded: see mission usage.
      A crew member (captain-, trooper-, scout- or judge-) is claimed only on
      the machine its latest ledger attempt ran on, and resumes that harness
      session with its harness and model. Once its attempt has ended it works
      in a detached copy of the mission worktree (<worktree>-<step>-revive),
      so it never shares files with the live step; a copy with no changes is
      removed after the turn. When the worktree is gone it replies
      "<actor> couldn't start: …".
`

func cmdDispatch(a Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		return emit(map[string]string{"usage": dispatchHelp}, nil)
	}
	for k := range a.Flags {
		if k != "once" && k != "drain" && k != "config" && k != "json" {
			return emit(nil, mission.Problem("usage", "dispatch does not take --%s; use mission dispatch [--once [--drain]] [--config FILE]", k))
		}
	}
	if len(a.Pos) != 1 {
		return emit(nil, mission.Problem("usage", "mission dispatch [--once] [--config FILE]"))
	}
	cfg, err := dispatchapp.LoadConfig(a.Get("config"), dispatchHarnessNamed)
	if err != nil {
		return emit(nil, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := openDirectBus(ctx, "dispatch")
	if err != nil {
		return emit(nil, ledger.BusError(err))
	}
	defer store.Close()
	for _, id := range cfg.Named(ledger.User()) {
		if err := store.RegisterActor(ctx, id, ""); err != nil {
			return emit(nil, ledger.BusError(err))
		}
	}
	d := dispatchapp.New(store, cfg, dispatchHarnessNamed, osproc.Starter{}, os.Stderr)
	if d.GitHub, err = githubIssuer(); err != nil {
		return emit(nil, err)
	}
	vault, _ := store.(grant.Vault)
	if d.Linear, err = linearIssuer(vault); err != nil {
		return emit(nil, err)
	}
	if s, err := loadApp(statePath(a), "mission dispatch"); err == nil {
		d.Crew = &dispatchapp.LedgerCrew{Worktree: s.worktree(), Agents: s.agents()}
	} else {
		fmt.Fprintf(os.Stderr, "mission dispatch: no ledger, so crew tags stay queued: %v\n", err)
	}
	machine, _ := os.Hostname()
	d.Ran = recordDispatched(store, machine)
	d.Drain = a.Has("drain")
	err = d.Run(ctx, a.Has("once"))
	jobs, jerr := d.Jobs(context.Background())
	return emit(map[string]any{"jobs": jsonList(jobs)}, errors.Join(err, jerr))
}

type dispatchHarness struct{ h harness.Harness }

func dispatchHarnessNamed(name string) (dispatchapp.Harness, error) {
	h, err := harness.Named(name)
	return dispatchHarness{h}, err
}

func (d dispatchHarness) Fresh(cwd, briefText, briefFile, model string) ([]string, string) {
	session := d.h.NewSession(cwd)
	return d.h.WithModel(harness.Expand(d.h.Headless, map[string]string{"session": session, "brief_text": briefText, "brief_file": briefFile}), model), session
}

func (d dispatchHarness) Resume(session, message, model string) []string {
	return d.h.WithModel(harness.Expand(d.h.ResumeHeadless, map[string]string{"session": session, "message": message}), model)
}

func (d dispatchHarness) Discover(cwd string, since time.Time) string {
	id, _ := d.h.DiscoverSession(cwd, since)
	return id
}
