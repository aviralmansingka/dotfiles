package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"mission.local/prototype/internal/adapters/githubsync"
	"mission.local/prototype/internal/adapters/linearsync"
	"mission.local/prototype/internal/adapters/slack"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

const syncHelp = `GitHub and Linear sync (polling, the same bus store):
  mission github run [--once]
      Needs GITHUB_TOKEN in the environment and $XDG_CONFIG_HOME/mission/github.yaml
      mapping repos [{repo: owner/name, channel: github/name, outbound: false}].
      PRs and issues become roots; comments, reviews, review comments and CI
      failures become replies; state, review, head, ci.*, tag.* and assignee.*
      labels track GitHub. outbound: true sends bus replies by people as comments.
  mission linear run [--once]
      Needs LINEAR_API_KEY and linear.yaml mapping [{team: ENG, channel: linear/eng}]
      (add project: ID to route one project). Issues become roots labeled issue,
      state, priority, project, tag.* and assignee.*; comments sync both ways, a
      root by a person opens an issue, and reactions on comments go to Linear.
  mission linear login
      Authorizes the Linear OAuth app as itself (actor=app) with read, write,
      issues:create and comments:create: it prints a link, waits for Linear's
      redirect on MISSION_LINEAR_REDIRECT (default http://localhost:8719/callback),
      and prints MISSION_LINEAR_REFRESH_TOKEN=... to a pipe, never a terminal.
      Needs MISSION_LINEAR_CLIENT_ID and MISSION_LINEAR_CLIENT_SECRET;
      scripts/mission-cloud linear runs it and stores the result in OpenBao.
  mission sync run
      Runs every bridge whose config file exists (slack, github, linear) together.
`

func cmdSync(a Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		return emit(map[string]string{"usage": syncHelp}, nil)
	}
	verb := a.At(0)
	if verb == "linear" && a.At(1) == "login" {
		return cmdLinearLogin(a)
	}
	if a.At(1) != "run" || len(a.Pos) != 2 || (verb == "sync" && a.Has("once")) {
		return emit(nil, mission.Problem("usage", "use mission %s run", verb))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch verb {
	case "github":
		err = runGitHub(ctx, a.Has("once"))
	case "linear":
		err = runLinear(ctx, a.Has("once"))
	default:
		err = runAll(ctx, a)
	}
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return 0
	}
	return emit(nil, err)
}

func runGitHub(ctx context.Context, once bool) error {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		return mission.Problem("usage", "set GITHUB_TOKEN in the environment; github.yaml never holds tokens")
	}
	path, err := githubsync.ConfigPath()
	if err != nil {
		return err
	}
	cfg, err := githubsync.LoadConfig(path)
	if err != nil {
		return ledger.BusError(err)
	}
	store, err := openBus(ctx)
	if err != nil {
		return ledger.BusError(err)
	}
	defer store.Close()
	client := githubsync.NewClient(token)
	if base := os.Getenv("GITHUB_API_URL"); base != "" {
		client.Base = strings.TrimSuffix(base, "/")
	}
	b := &githubsync.Bridge{Store: store, Links: store, API: client, Config: cfg,
		Report: func(err error) { fmt.Fprintln(os.Stderr, "mission github:", err) }}
	if once {
		return b.Once(ctx)
	}
	return b.Run(ctx)
}

func runLinear(ctx context.Context, once bool) error {
	key := os.Getenv("LINEAR_API_KEY")
	if key == "" {
		return mission.Problem("usage", "set LINEAR_API_KEY in the environment; linear.yaml never holds keys")
	}
	path, err := linearsync.ConfigPath()
	if err != nil {
		return err
	}
	cfg, err := linearsync.LoadConfig(path)
	if err != nil {
		return ledger.BusError(err)
	}
	store, err := openBus(ctx)
	if err != nil {
		return ledger.BusError(err)
	}
	defer store.Close()
	b := &linearsync.Bridge{Store: store, Links: store, API: linearsync.NewClient(key), Config: cfg,
		Report: func(err error) { fmt.Fprintln(os.Stderr, "mission linear:", err) }}
	if once {
		return b.Once(ctx)
	}
	return b.Run(ctx)
}

func runAll(ctx context.Context, a Args) error {
	var runs []func(context.Context) error
	for _, bridge := range []struct {
		path func() (string, error)
		run  func(context.Context) error
	}{
		{slack.ConfigPath, func(ctx context.Context) error { return runSlack(ctx, a) }},
		{githubsync.ConfigPath, func(ctx context.Context) error { return runGitHub(ctx, false) }},
		{linearsync.ConfigPath, func(ctx context.Context) error { return runLinear(ctx, false) }},
	} {
		path, err := bridge.path()
		if err != nil {
			return err
		}
		if _, err := os.Stat(path); err == nil {
			runs = append(runs, bridge.run)
		}
	}
	if len(runs) == 0 {
		return mission.Problem("usage", "no slack.yaml, github.yaml or linear.yaml under $XDG_CONFIG_HOME/mission")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, len(runs))
	for _, run := range runs {
		go func() { done <- run(ctx) }()
	}
	return <-done
}
