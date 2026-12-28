package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/adapters/rex"
	"mission.local/prototype/internal/adapters/unfurl"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/spend"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ui/holotable"
)

const holotableHelp = `Holotable, the chat TUI over the same bus store:
  mission holotable [--as PROFILE] [--demo] [--no-unfurl]   (alias: mission holo)
      Slack-style: a sidebar of Inbox, Tags, Tasks, Clones, a Channels
      section and one section per repo (m/<repo>/<slug> shows as
      # <slug>) with unread badges; messages grouped by author with day
      and New dividers; thread summaries under roots; a thread flyout.
      Vim keys: j/k, gg/G, ctrl+d/u; tab or ctrl+h/l between panes;
      enter opens; za folds a section; ] and [ open the next and
      previous unread channel with focus in it; t toggles the thread; gi
      and gt go to the inbox and tasks; ctrl+o goes back to the previous
      place (no forward key: ctrl+i is tab); i writes in the composer,
      or in the thread's reply box when the thread has focus; ? lists
      every binding. Posts
      from other processes show live; a pane at its bottom follows them,
      else it shows "↓ N new". It starts on the channel last opened
      (else #general) with focus in the sidebar, as a preview: roots
      drawn advance your read position only once you open the channel
      with enter, ] or [, or move focus into it; moving the sidebar
      cursor only previews and closes the thread flyout. G reads every
      root; badges count unread roots (n+ when a channel has too many to
      count). Tags shows unread followed roots and replies, including tagged
      roots, until the thread pane draws them.
      Inbox (gi) shows unread entries first, with reason badges; human inboxes
      show decisions, failures and checkpoints. U toggles unread-only;
      1–7 filter all/mention/thread/channel/decision/failure/checkpoint;
      2, mentions only, lists a person's mentions from Tags.
      enter opens the entry in its channel and thread; m marks one read,
      u marks it unread, M marks all inbox entries through its message id
      (across filters); s snoozes it until a time (1h, 17:00, tomorrow
      9:00), when it comes back unread; d marks it done and drops it. On a
      phone the action sheet has Snooze…, Done and Filters…. On a
      checkpoint post (inbox or mission channel), A approves it and V asks
      for changes, each after a note: mission accept, or mission retry of
      the step it follows; the result shows in the status bar. Tags lists
      one root per followed thread with unread messages and its count,
      then the watched threads.
      The Projects view lists each project with its channels. + makes a
      project; I imports projects from Linear, whose tickets then sit under
      them; space marks a channel or a whole project, X marks every finished
      mission, and A archives the marks (or restores archived ones).
      Outside tasks, f watches or unwatches: the sidebar selects a channel;
      the main or thread pane selects a thread (Watch thread on the phone
      sheet). Stars mark watches in the sidebar, with unread counts.
      A live mention rings BEL and sends OSC 9. In holotable.json, set
      actors.<actor>.notifications.bell or .osc9 to false to disable either
      independently (both default true; restart to load changes).
      Tasks never mark anything.
      /later every 2h TEXT, every day 17:00 TEXT and every weekday 9:00
      TEXT repeat; the Scheduled list shows each repeat, and r changes it
      (or off ends it).
      Tasks (gt) is the Vercel board's task view over mission steps: state
      tabs open waiting ready claimed blocked completed failed canceled all
      (h/l or 1-9), oldest first, with each step's state, id and title,
      holder and live lease countdown or other state fact, channel and age.
      / filters with channel: label: owner: for: tokens shown as chips; x
      or backspace removes the last. enter opens the task card (state,
      owner, for, needs, held, result, reason), the keys that work on the
      step now, the event history, and o opens the step's thread,
      where replies go: the tasks view and the card have no composer.
      On an open card a captain or trooper claims (c: mission claim),
      releases (r: mission release), renews (n: mission heartbeat) and
      blocks a step for a person (b: mission progress needs-input). u is
      mission accept on a checkpoint, mission resume on a stopped mission,
      else mission progress working. R is mission retry, or mission reopen
      once the mission failed or was canceled. X is mission cancel, which
      ends the whole mission. The general accepts, resumes, retries,
      reopens and cancels. Keys that take a note ask for it; esc runs nothing.
      Tasks read the missions ledger on the bus:
      waiting (an earlier step is not done), ready (claimable), claimed
      (a live claim, its lease counting down from the last heartbeat),
      blocked (a checkpoint, a question, a stuck report or a stopped crew),
      completed, failed and canceled. They follow the bus and re-read the
      ledger every 5s. --demo shows
      demo steps instead, which change on their own every
      $MISSION_DEMO_TASK_EVERY (default 20s).
      ctrl+k (or ctrl+p) jumps, fuzzy, to a channel, a recent thread, an
      actor (which filters the view by that author) or a view; gc focuses
      the sidebar's channels (on the last one) to pick with j/k and enter. Outside tasks, / filters the view with by:ACTOR
      label:k=v text:WORDS and, in the inbox, reason:R, through the bus
      read filters; x drops the last chip and esc clears them. ctrl+a
      switches the acting profile: pick an actor or type a new profile
      name; unread counts and the inbox follow. y yanks the selected
      message id and y y "mission read ID" to the clipboard (OSC 52).
      e runs the selected message's shell commands (bash, sh, shell, zsh
      and console fences): pick them, enter runs, A runs all. Inside Rex,
      one command types into a shell float; several open a rail of them
      beside one shell float each (mission holotable rail SPEC): j/k shows
      one, l focuses it, ctrl+] comes back, x stops, r/R rerun, p posts the
      results to the thread, q closes. space expands and pins a long message.
      Fold state, the last view and the last channel are kept per actor
      (the next start opens there) in $MISSION_HOLOTABLE_STATE, else
      $XDG_STATE_HOME/mission/holotable.json (~/.local/state/mission/).
      gv views the selected message's attachment in a full-screen pane:
      images (kitty or iTerm2 graphics when the terminal has them, else
      half blocks), code highlighted with line numbers, Markdown, JSON,
      CSV/TSV tables, PDF metadata, and a hex peek of anything else; o
      opens it in the default app and q closes it. Links in a message
      unfurl into cards under it (GitHub PRs and issues, Linear issues
      with LINEAR_API_KEY, Slack permalinks (synced, or read with
      MISSION_SLACK_BOT_TOKEN), OpenGraph pages),
      cached on the bus; x removes a message's previews. --no-unfurl or
      MISSION_UNFURL=off turns fetching off.
      --demo seeds a fresh temporary store (MISSION_BUS) and removes it on
      exit. With MISSION_DEMO_BUS=PATH (a file that does not exist yet) it
      seeds that file instead and keeps it, so other processes can post to it.
`

// holotableOptions are the only options holotable takes.
var holotableOptions = []string{"as", "help", "demo", "no-unfurl"}

// signalGrace is how long a signalled holotable gets to wind down through its
// own deferred cleanup before the signal handler cleans up and exits.
const signalGrace = 2 * time.Second

// cmdHolotable runs the chat TUI. It owns the terminal, so it returns an exit
// code; errors before the program starts are reported as a JSON envelope.
func cmdHolotable(a Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		fmt.Print(holotableHelp)
		return 0
	}
	keys := make([]string, 0, len(a.Flags))
	for k := range a.Flags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !slices.Contains(holotableOptions, k) {
			return emit(nil, mission.Problem("usage", "holotable does not take --%s; see mission holotable --help", k))
		}
	}
	if len(a.Pos) == 3 && a.Pos[1] == "rail" && len(a.Command) == 0 {
		return cmdHolotableRail(a, a.Pos[2])
	}
	if len(a.Pos) > 1 || len(a.Command) > 0 {
		return emit(nil, mission.Problem("usage", "holotable takes no arguments; see mission holotable --help"))
	}
	actor, err := ledger.Actor(busProfile(a))
	if err != nil {
		return emit(nil, err)
	}
	demoBus := os.Getenv("MISSION_DEMO_BUS")
	if a.Has("demo") && demoBus != "" {
		if _, err := os.Stat(demoBus); err == nil {
			return emit(nil, mission.Problem("usage", "MISSION_DEMO_BUS %s already exists; --demo seeds only a new store", demoBus))
		}
	}
	if !terminal() {
		return emit(nil, mission.Problem("usage", "holotable requires a terminal; use mission read for JSON"))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cleanup := func() {}
	if a.Has("demo") {
		var err error
		if cleanup, err = setupDemo(demoBus); err != nil {
			return emit(nil, err)
		}
		defer cleanup()
	}
	// A hang-up, kill, or interrupt cancels the program so the deferred
	// cleanup runs; if it cannot wind down in time, the handler cleans up.
	signalled, release := trapSignals(cancel, cleanup, signalGrace, os.Exit, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	defer release()
	s, err := openBus(ctx)
	if err != nil {
		return emit(nil, ledger.BusError(err))
	}
	defer s.Close()
	var opts []holotable.Option
	if a.Has("demo") {
		if err := holotable.SeedDemo(ctx, s); err != nil {
			return emit(nil, ledger.BusError(err))
		}
		tasks, err := holotable.SeedDemoTasks(ctx, s)
		if err != nil {
			return emit(nil, ledger.BusError(err))
		}
		every, err := demoTaskEvery()
		if err != nil {
			return emit(nil, err)
		}
		go tasks.Run(ctx, every)
		demo := holotable.NewDemoMissions(time.Now())
		go demo.Work(ctx)
		opts = append(opts, holotable.WithCheckpoints(demo), holotable.WithTasks(tasks), holotable.WithProjects(holotable.NewDemoProjects()), holotable.WithMissions(demo), holotable.WithMissionRepo("dotfiles"), holotable.WithTickets(holotable.NewDemoTickets(time.Now())))
	}
	if !a.Has("demo") {
		go followTrackers(ctx, statePath(a), s, 10*time.Second, false, func(context.Context, error) {})
		opts = append(opts, holotable.WithCheckpoints(holotableCheckpoints{vault: statePath(a)}), holotable.WithTaskRunner(holotableTaskRunner{vault: statePath(a)}), holotable.WithAgents(newHolotableAgents(statePath(a))), holotableTasks(statePath(a), s))
		if projects, ok := holotableProjectSource(statePath(a), s); ok {
			opts = append(opts, projects)
		}
		opts = append(opts, holotableTickets(ctx, s)...)
		opts = append(opts, holotableMissions(statePath(a), s)...)
		if st, err := storeOn(statePath(a), s); err == nil {
			go followUsage(ctx, newApp(st, "mission holotable"), s, func(error) {})
		}
	}
	rates, err := spend.LoadRates(spend.RatesPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "mission holotable: clones are unpriced:", err)
	}
	if a.Has("demo") {
		if err := holotable.SeedDemoClones(ctx, s, time.Now()); err != nil {
			return emit(nil, ledger.BusError(err))
		}
		rates = holotable.DemoRates
	}
	opts = append(opts, holotable.WithClones(s, rates), holotable.WithNotes(s))
	if block := os.Getenv("REX_BLOCK"); block != "" {
		opts = append(opts, holotable.WithKeyboard(&rexKeyboard{rex: rex.CLI{}, block: block, session: os.Getenv("REX_SESSION")}), holotable.WithCommandRunner(newHolotableRuns(statePath(a), busProfile(a))))
	}
	if !a.Has("no-unfurl") && !unfurl.Off(os.Getenv) {
		opts = append(opts, holotable.WithUnfurler(unfurl.New(s, s)))
	}
	if err := holotable.Run(ctx, decisionBus{Store: s, Args: a}, actor, opts...); err != nil {
		if signalled() || errors.Is(err, tea.ErrInterrupted) || errors.Is(err, tea.ErrProgramKilled) {
			return 1
		}
		return emit(nil, err)
	}
	return 0
}

// demoTaskEvery is how often the demo task source changes a step:
// $MISSION_DEMO_TASK_EVERY as a Go duration, else 20s.
func demoTaskEvery() (time.Duration, error) {
	v := os.Getenv("MISSION_DEMO_TASK_EVERY")
	if v == "" {
		return 20 * time.Second, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, mission.Problem("usage", "MISSION_DEMO_TASK_EVERY %q is not a positive duration such as 20s", v)
	}
	return d, nil
}

// setupDemo points MISSION_BUS at the demo store: demoBus when set, else a
// new temporary directory that cleanup removes. The demo always keeps its
// fold state beside its store, so it never writes the user's state file,
// even when MISSION_HOLOTABLE_STATE names it.
func setupDemo(demoBus string) (cleanup func(), err error) {
	cleanup = func() {}
	if demoBus == "" {
		dir, err := os.MkdirTemp("", "holotable-demo-")
		if err != nil {
			return cleanup, err
		}
		var once sync.Once
		cleanup = func() { once.Do(func() { os.RemoveAll(dir) }) }
		demoBus = filepath.Join(dir, "bus.db")
	}
	os.Setenv("MISSION_BUS", demoBus)
	os.Setenv(holotable.StateEnv, demoBus+".holotable.json")
	return cleanup, nil
}

// trapSignals calls stop when one of sigs arrives. If release has not been
// called grace later, it runs cleanup and exits with 128+signal, so a hung
// terminal still leaves nothing behind. signalled reports whether a signal
// arrived; release stops the trap.
func trapSignals(stop, cleanup func(), grace time.Duration, exit func(int), sigs ...os.Signal) (signalled func() bool, release func()) {
	ch := make(chan os.Signal, 1)
	done := make(chan struct{})
	var (
		mu  sync.Mutex
		got bool
	)
	signal.Notify(ch, sigs...)
	go func() {
		select {
		case sig := <-ch:
			mu.Lock()
			got = true
			mu.Unlock()
			stop()
			select {
			case <-done:
			case <-time.After(grace):
				cleanup()
				code := 1
				if s, ok := sig.(syscall.Signal); ok {
					code = 128 + int(s)
				}
				exit(code)
			}
		case <-done:
		}
	}()
	var once sync.Once
	return func() bool {
			mu.Lock()
			defer mu.Unlock()
			return got
		}, func() {
			once.Do(func() {
				signal.Stop(ch)
				close(done)
			})
		}
}
