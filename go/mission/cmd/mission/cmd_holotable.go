package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/adapters/board"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ui/holotable"
)

const holotableHelp = `Holotable, the chat TUI over the same bus store:
  mission holotable [--as PROFILE] [--vault PATH | --demo]   (alias: mission holo)
      Slack-style: a sidebar of Inbox, Tags, Board, a Channels
      section and one section per repo (m/<repo>/<slug> shows as
      # <slug>) with unread badges; messages grouped by author with day
      and New dividers; thread summaries under roots; a thread flyout.
      Vim keys: j/k, gg/G, ctrl+d/u; tab or ctrl+h/l between panes;
      enter opens; za folds a section; ] and [ open the next and
      previous unread channel with focus in it. ctrl+o goes back to the
      previous place (no forward key: ctrl+i is tab). Outside the Board,
      t toggles the thread and i writes in the composer or in the focused
      thread's reply box. ? lists the keys for the current view.
      Posts from other processes show live; a pane at its bottom follows them,
      else it shows "↓ N new". It starts on the channel last opened
      (else #general) with focus in the sidebar, as a preview: roots
      drawn advance your read position only once you open the channel
      with enter, ] or [, or move focus into it; moving the sidebar
      cursor only previews and closes the thread flyout. G reads every
      root; badges count unread roots (n+ when a channel has too many to
      count).
      Inbox (gi) shows unread entries first, with reason badges; human inboxes
      show decisions, failures and checkpoints. U toggles unread-only;
      1–7 filter all/mention/thread/channel/decision/failure/checkpoint.
      enter opens the entry in its channel and thread; m marks one read.
      M marks all inbox entries through its message id (across filters).
      In message views, u marks the selected message's inbox entry unread.
      Tags (gt) lists one root per followed thread and counts unread
      messages, including tagged roots, until the thread pane draws them.
      Outside the Board, f toggles follow: the sidebar selects a channel;
      the main or thread pane selects a thread. Stars show follows in the
      sidebar, including followed threads that have no unread replies.
      A live mention rings BEL and sends OSC 9. In holotable.json, set
      actors.<actor>.notifications.bell or .osc9 to false to disable either
      independently (both default true; restart to load changes).
      Board (gb) groups live mission steps by status. It reads --vault PATH
      (default $MISSION_VAULT or ~/vault) without creating a missing vault.
      / filters with group:blocked, role:trooper, harness:pi, channel:,
      label:, owner: or for: tokens; backspace removes the last chip.
      enter opens step details and event history; q closes them. The Board
      never marks messages read and has no composer. o opens the step's
      thread for replies. --demo uses simulated steps that change every
      $MISSION_DEMO_BOARD_EVERY (default 20s).
      ctrl+k (or ctrl+p) jumps, fuzzy, to a channel, a recent thread, an
      actor (which filters the view by that author) or a view; gc focuses
      the sidebar's channels (on the last one) to pick with j/k and enter.
      Outside the Board, / filters the view with by:ACTOR label:k=v
      text:WORDS and, in the inbox, reason:R, through the bus
      read filters; x drops the last chip and esc clears them. ctrl+a
      switches the acting profile: pick an actor or type a new profile
      name; unread counts and the inbox follow. y yanks the selected
      message id and y y "mission read ID" to the clipboard (OSC 52).
      Fold state, the last view and the last channel are kept per actor
      (the next start opens there) in $MISSION_HOLOTABLE_STATE, else
      $XDG_STATE_HOME/mission/holotable.json (~/.local/state/mission/).
      --demo seeds a fresh temporary store (MISSION_BUS) and removes it on
      exit. With MISSION_DEMO_BUS=PATH (a file that does not exist yet) it
      seeds that file instead and keeps it, so other processes can post to it.
`

// holotableOptions are the only options holotable takes.
var holotableOptions = []string{"as", "help", "demo", "vault"}

// signalGrace is how long a signalled holotable gets to wind down through its
// own deferred cleanup before the signal handler cleans up and exits.
const signalGrace = 2 * time.Second

// cmdHolotable runs the chat TUI. It owns the terminal, so it returns an exit
// code; errors before the program starts are reported as a JSON envelope.
func cmdHolotable(a platform.Args, parseErr error) int {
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
	if a.Has("demo") && a.Has("vault") {
		return emit(nil, mission.Problem("usage", "holotable does not take --vault with --demo"))
	}
	if len(a.Pos) > 1 || len(a.Command) > 0 {
		return emit(nil, mission.Problem("usage", "holotable takes no arguments; see mission holotable --help"))
	}
	actor, err := busActor(busProfile(a))
	if err != nil {
		return emit(nil, err)
	}
	demoBus := os.Getenv("MISSION_DEMO_BUS")
	if a.Has("demo") && demoBus != "" {
		if _, err := os.Stat(demoBus); err == nil {
			return emit(nil, mission.Problem("usage", "MISSION_DEMO_BUS %s already exists; --demo seeds only a new store", demoBus))
		}
	}
	if !platform.Terminal() {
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
	s, err := sqlitebus.OpenDefault(ctx)
	if err != nil {
		return emit(nil, busCLIError(err))
	}
	defer s.Close()
	var src holotable.BoardSource
	var runner holotable.Runner
	if a.Has("demo") {
		if err := holotable.SeedDemo(ctx, s); err != nil {
			return emit(nil, busCLIError(err))
		}
		demo, err := holotable.SeedDemoBoard(ctx, s)
		if err != nil {
			return emit(nil, busCLIError(err))
		}
		every, err := demoBoardEvery()
		if err != nil {
			return emit(nil, err)
		}
		go demo.Run(ctx, every)
		src = demo
	} else {
		runner = missionRunner{vaultPath(a)}
		src, err = liveBoard(a, s)
		if err != nil {
			return emit(nil, err)
		}
	}
	if err := holotable.Run(ctx, decisionBus{Store: s, Args: a}, actor, holotable.WithBoard(src), holotable.WithRunner(runner)); err != nil {
		if signalled() || errors.Is(err, tea.ErrInterrupted) || errors.Is(err, tea.ErrProgramKilled) {
			return 1
		}
		return emit(nil, err)
	}
	return 0
}

type missionRunner struct{ vault string }

func (r missionRunner) Run(ctx context.Context, actor string, args ...string) (string, error) {
	_, profile, _ := strings.Cut(actor, "/")
	cmd := exec.CommandContext(ctx, "mission", args...)
	cmd.Env = append(os.Environ(), "MISSION_ACTOR="+profile, "MISSION_VAULT="+r.vault)
	out, err := cmd.CombinedOutput()
	var response struct {
		Error struct{ Message string }
		Data  struct {
			Action, Command, Status string
			State                   struct{ Status string }
			Attempt                 struct{ ID, Status string }
		}
	}
	if json.Unmarshal(out, &response) == nil {
		if response.Error.Message != "" {
			return "", errors.New(response.Error.Message)
		}
		d := response.Data
		if result := strings.TrimSpace(strings.Join([]string{d.Action, d.Command, d.Status, d.State.Status, d.Attempt.Status, d.Attempt.ID}, " ")); result != "" {
			return result, err
		}
	}
	return string(out), err
}

func liveBoard(a platform.Args, s *sqlitebus.Store) (*board.Source, error) {
	v, err := vaultfs.OpenReader(vaultPath(a))
	if err != nil {
		return nil, err
	}
	return &board.Source{Tracker: v, Vault: v, Bus: s, Now: time.Now}, nil
}

func demoBoardEvery() (time.Duration, error) {
	name := "MISSION_DEMO_BOARD_EVERY"
	if os.Getenv(name) == "" {
		name = "MISSION_DEMO_TASK_EVERY"
	}
	v := os.Getenv(name)
	if v == "" {
		return 20 * time.Second, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, mission.Problem("usage", "%s %q is not a positive duration such as 20s", name, v)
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
