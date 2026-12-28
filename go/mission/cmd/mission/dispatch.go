package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mission.local/prototype/internal/adapters/loginsock"
	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/adapters/sqlitebus"
	dispatchapp "mission.local/prototype/internal/app/dispatch"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/grant"
)

const dispatchHelp = `Cold wake (the same bus store):
  mission dispatch [--running]
      List the headless turns that are running now and exit: one line per
      job. --json returns {"jobs": [...]}. With nothing running it prints
      nothing.
  mission dispatch [--once] [--config FILE]
      Answer mentions of agents that have no live session: for each unread tag
      of an agent by a person, start or resume a headless harness session for
      that agent and thread, react 👀, show typing, and post its stdout as the
      reply. Jobs for one agent in one thread run in order; threads run in
      parallel up to concurrency. After the last try it posts
      "<actor> couldn't start: <reason>". --once exits when no job is open.
      Config: $MISSION_DISPATCH_CONFIG or $XDG_CONFIG_HOME/mission/dispatch.yaml;
      MISSION_DISPATCH_HARNESS, MISSION_DISPATCH_MODEL and MISSION_DISPATCH_CWD
      override it. Model keys come from the environment, never the config.
      Per actor, prompt_file (relative to the config) opens a fresh session's
      brief with that persona; claim: [PATTERN...] limits this dispatcher to
      those actors, leaves other tags queued for another dispatcher, and
      registers the ones it names without a glob, so they can be tagged
      before they ever post.
      With MISSION_GITHUB_APP_ID, MISSION_GITHUB_INSTALLATION_ID and
      MISSION_GITHUB_APP_PRIVATE_KEY set, each turn gets a GitHub App
      installation token (GH_TOKEN) for the repos the config's github: section
      gives its channel (repos, channels: {PATTERN: [REPO...]}, permissions);
      the harness never sees the App's key. With MISSION_LINEAR_CLIENT_ID,
      MISSION_LINEAR_CLIENT_SECRET, MISSION_LINEAR_STATE_KEY and the
      MISSION_LINEAR_REFRESH_TOKEN mission linear login printed, each turn gets
      a Linear access token (LINEAR_API_KEY); the rotating refresh token stays
      sealed in the bus database. The config's linear: section lists the team
      keys agents may use (teams: [KEY...]); a turn gets no token while the
      Linear app can reach any other team. A pi session answering a tag from its
      Rex pane gets the same tokens for its shell commands from this process,
      over a private socket in the state directory, and new ones before they
      expire. They stay in memory and go when the turn ends.
      The bus may be a file, a database or the lab's server over https, and
      several dispatchers may share it. A repo's machine (mission repo machine)
      or a mission's machine:NAME label says which one answers in that mission's
      channel and starts its captain. Work with no machine goes to every
      dispatcher that claims it, except one whose config says homed_only: true;
      give all but one that line.
      On start it seats again, with their sessions, the captains and running
      steps of this machine's open missions that a restart cut off in Rex.
      After that it watches the captains this machine seated in Rex. One with no
      heartbeat for 2 minutes is seated again with its session, once; if it is
      lost again within 10 minutes, one post in the mission's channel tags
      @commander and lands in your inbox. A machine never revives another machine's captain.
      It also wakes a captain of this machine whose mission is parked or merging,
      30 minutes after the captain's last turn, to check whether it can go on.
      check_every: 15m in the config changes that for all missions, the mission
      label check_every for one, and mission park --check-every for one wait;
      off turns it off, and 5m is the least. A check that finds nothing posts
      nothing.
      When a mission finishes, fails for good, opens or fails to open its pull
      request, reaches a checkpoint, asks for a decision, or loses its captain
      for good, its project's commander reports it in #commander. Events of one
      project within a minute become one report. If the commander's turns all
      fail, or its tab stays silent for the config's timeout, the plain events
      are posted instead.
      Each turn's token usage is read from the harness transcript and
      recorded, as are those of crew and commander tabs on this machine, every
      minute: see mission usage.
      A crew member (captain-, trooper-, scout- or judge-) is claimed only on
      the machine its latest ledger attempt ran on, and resumes that harness
      session with its harness and model. A judge that has not run starts
      fresh on its step's judge_model label. Where rex is installed, a pi session
      resumes live in its project's Rex session: the captain in its mission's
      tab, a trooper, scout or judge in a minimized float over that tab. It
      answers from there, takes later tags, and closes after 30 idle minutes.
      Other harnesses answer headless. The commander on pi has one tab,
      commander, first in each project's session, with one conversation for the
      project: a tag in m/REPO/SLUG goes to that mission's project, any other to
      the project of the commander's cwd. The tab takes its model from pi's
      settings and stays open; if it is gone, the next message opens it. Once its attempt has ended it works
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
		if k != "once" && k != "config" && k != "json" && k != "running" {
			return emit(nil, mission.Problem("usage", "dispatch does not take --%s; use mission dispatch [--once] [--running] [--config FILE]", k))
		}
	}
	if len(a.Pos) != 1 {
		return emit(nil, mission.Problem("usage", "mission dispatch [--once] [--running] [--config FILE]"))
	}
	if a.Has("running") {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		store, err := openBus(ctx)
		if err != nil {
			return emit(nil, ledger.BusError(err))
		}
		defer store.Close()
		jobs, err := dispatchapp.Running(ctx, store)
		if err != nil {
			return emit(nil, ledger.BusError(err))
		}
		if a.Has("json") {
			return emit(map[string]any{"jobs": jsonList(jobs)}, nil)
		}
		for _, j := range jobs {
			fmt.Printf("running  %s  message #%d\n", j.Actor, j.Message)
		}
		return 0
	}
	cfg, err := dispatchapp.LoadConfig(a.Get("config"), dispatchHarnessNamed)
	if err != nil {
		return emit(nil, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := openBus(ctx)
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
		crew := &dispatchapp.LedgerCrew{Worktree: s.worktree(), Agents: s.agents()}
		d.Crew = crew
		if _, err := s.Procs.LookPath("rex"); err == nil {
			d.Panes = crew
			s.Dispatches = func() bool { return true }
			if !a.Has("once") {
				if err := offerLogins(ctx, d, s.Store.Root()); err != nil {
					return emit(nil, err)
				}
			}
			d.Cody = &dispatchapp.Tabs{Ledger: s.ledger(), Repos: s.Store.Repos, Seats: s.seats(), Commander: s.commander(), Machine: s.Git.Machine()}
		}
		if !a.Has("once") {
			if d.Panes != nil {
				go func() {
					recoverMissions(ctx, s)
					watchCaptains(ctx, s, cfg.CheckEvery.Every())
				}()
			}
			go followUsage(ctx, s, store, func(err error) { fmt.Fprintln(os.Stderr, "mission dispatch:", err) })
		}
	} else {
		fmt.Fprintf(os.Stderr, "mission dispatch: no ledger, so crew tags stay queued: %v\n", err)
	}
	machine, _ := os.Hostname()
	d.Ran = recordDispatched(store, machine)
	if _, local := store.(*sqlitebus.Store); !local {
		d.Settle(2 * time.Second)
	}
	err = d.Run(ctx, a.Has("once"))
	jobs, jerr := d.Jobs(context.Background())
	return emit(map[string]any{"jobs": jsonList(jobs)}, errors.Join(err, jerr))
}

func offerLogins(ctx context.Context, d *dispatchapp.Dispatcher, state string) error {
	if d.GitHub == nil && d.Linear == nil {
		return loginsock.Withdraw(state)
	}
	return loginsock.Serve(ctx, state, func(ctx context.Context, a loginsock.Ask) (loginsock.Login, error) {
		env, expires, err := d.Logins(ctx, a.Actor, a.Channel)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mission dispatch: logins for %s in %s: %v\n", a.Actor, a.Channel, err)
		}
		return loginsock.Login{Env: env, Expires: expires}, err
	})
}

func recoverMissions(ctx context.Context, s *app) {
	for wait := 5 * time.Second; wait < 10*time.Minute; wait *= 2 {
		back, err := sortie.Recovery{Sorties: s.sorties()}.Recover(osproc.BootedAt())
		for _, v := range back {
			fmt.Fprintf(os.Stderr, "mission dispatch: %s lost its captain; %s is back with %d runs\n", v.Handle, v.Captain, len(v.Runs))
		}
		if err == nil {
			return
		}
		fmt.Fprintf(os.Stderr, "mission dispatch: recover: %v; trying again in %s\n", err, wait)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func watchCaptains(ctx context.Context, s *app, checkEvery time.Duration) {
	lookout := s.lookout()
	checkups := s.checkups(checkEvery)
	tick := time.NewTicker(s.BeatEvery)
	defer tick.Stop()
	for {
		back, err := lookout.Look(time.Now(), osproc.BootedAt())
		for _, v := range back {
			fmt.Fprintf(os.Stderr, "mission dispatch: %s went silent; %s is back, %d lost runs restarted\n", v.Handle, v.Captain, len(v.Runs))
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "mission dispatch: captains:", err)
		}
		if err := checkups.Look(time.Now()); err != nil {
			fmt.Fprintln(os.Stderr, "mission dispatch: timed checks:", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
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
