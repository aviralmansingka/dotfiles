package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"mission.local/prototype/internal/adapters/slack"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ui/holotable"
)

const slackHelp = `Slack sync over Socket Mode (the same bus store):
  mission slack run [--state-dir PATH]
      Needs MISSION_SLACK_APP_TOKEN (xapp-) and MISSION_SLACK_BOT_TOKEN (xoxb-)
      in the environment, and $XDG_CONFIG_HOME/mission/slack.yaml (default
      ~/.config/mission/slack.yaml) mapping channels {C0123: general} and
      users {U0456: aviral}. Unmapped Slack users post as slack.<USERID>.
      Posts, replies, edits, deletes, reactions and files sync both ways;
      an agent at work shows "is thinking…" (assistant:write) or a 👀 in Slack.
      MISSION_SLACK_DEBUG=1 logs what it skips.
  mission slack sync
      One outbound pass (bus to Slack) with only MISSION_SLACK_BOT_TOKEN, for
      the cloud, where mission serve takes Slack's Events API at /slack/events.
`

func cmdSlack(a Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		return emit(map[string]string{"usage": slackHelp}, nil)
	}
	if (a.At(1) != "run" && a.At(1) != "sync") || len(a.Pos) != 2 {
		return emit(nil, mission.Problem("usage", "use mission slack run, or mission slack sync for one outbound pass"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	run := runSlack
	if a.At(1) == "sync" {
		run = syncSlackOnce
	}
	err := run(ctx, a)
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return 0
	}
	return emit(nil, err)
}

func runSlack(ctx context.Context, a Args) error {
	appToken, botToken := os.Getenv("MISSION_SLACK_APP_TOKEN"), os.Getenv("MISSION_SLACK_BOT_TOKEN")
	if appToken == "" || botToken == "" {
		return mission.Problem("usage", "set MISSION_SLACK_APP_TOKEN (xapp-...) and MISSION_SLACK_BOT_TOKEN (xoxb-...) in the environment; slack.yaml never holds tokens")
	}
	client, err := slack.Dial(appToken, botToken)
	if err != nil {
		return mission.Problem("usage", "%s", err)
	}
	store, err := openBus(ctx)
	if err != nil {
		return ledger.BusError(err)
	}
	defer store.Close()
	bridge, err := newSlackBridge(ctx, store, a, client)
	if err != nil {
		return err
	}
	cursor, err := bridge.Cursor(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- bridge.Sync(ctx, cursor) }()
	go func() {
		done <- client.Listen(ctx, func(m slack.Message) {
			if err := bridge.Inbound(ctx, m); err != nil {
				reportSlack(err)
			}
		}, func(r slack.Reaction) {
			if err := bridge.InboundReaction(ctx, r); err != nil {
				reportSlack(err)
			}
		})
	}()
	return <-done
}

// syncSlackOnce mirrors bus changes since the Slack cursor in one pass: the
// cloud runs it after writes and on a schedule instead of a Socket Mode loop.
func syncSlackOnce(ctx context.Context, a Args) error {
	client, err := slackWebClient()
	if err != nil {
		return err
	}
	store, err := openBus(ctx)
	if err != nil {
		return ledger.BusError(err)
	}
	defer store.Close()
	bridge, err := newSlackBridge(ctx, store, a, client)
	if err != nil {
		return err
	}
	cursor, err := bridge.Cursor(ctx)
	if err != nil {
		return err
	}
	rev, err := store.Rev(ctx)
	if err != nil {
		return err
	}
	return bridge.Outbound(ctx, cursor, rev)
}

func slackWebClient() (*slack.Client, error) {
	botToken := os.Getenv("MISSION_SLACK_BOT_TOKEN")
	if botToken == "" {
		return nil, mission.Problem("usage", "set MISSION_SLACK_BOT_TOKEN (xoxb-...) in the environment")
	}
	client, err := slack.NewClient(botToken)
	if err != nil {
		return nil, mission.Problem("usage", "%s", err)
	}
	return client, nil
}

func reportSlack(err error) { fmt.Fprintln(os.Stderr, "mission slack:", err) }

func newSlackBridge(ctx context.Context, store missionBus, a Args, client *slack.Client) (*slack.Bridge, error) {
	path, err := slack.ConfigPath()
	if err != nil {
		return nil, err
	}
	cfg, err := slack.LoadConfig(path)
	if err != nil {
		return nil, ledger.BusError(err)
	}
	botUser, scopes, err := client.BotUser(ctx)
	if err != nil {
		return nil, err
	}
	if cfg.Commander() == "" {
		reportSlack(fmt.Errorf("%s maps no single person and sets no commander, so a tag of the app reaches nobody; add commander: <you>/commander", path))
	}
	bridge := &slack.Bridge{Store: decisionBus{Store: store, Args: a}, API: client, Config: cfg, BotUser: botUser, Username: slackUsername,
		Blob: func(ctx context.Context, at bus.Attachment) ([]byte, error) {
			_, path, err := store.Attachment(ctx, strconv.FormatInt(at.ID, 10))
			if err != nil {
				return nil, err
			}
			return os.ReadFile(path)
		},
		Report: reportSlack, Assistant: slices.Contains(scopes, "assistant:write")}
	if os.Getenv("MISSION_SLACK_DEBUG") != "" {
		bridge.Debug = func(format string, args ...any) { fmt.Fprintf(os.Stderr, "mission slack: "+format+"\n", args...) }
	}
	return bridge, nil
}

func slackUsername(actor, name string) string {
	badge, _, _, _ := holotable.RoleBadge(actor)
	return strings.TrimSpace(badge) + " " + name
}
