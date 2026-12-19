package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/adapters/slack"
	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/app/wake"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/proc"
)

const serveHelp = `Serve the bus over HTTP (the remote bus that MISSION_BUS=https://... reaches):
  mission serve [--listen ADDR]
      Serves the store MISSION_BUS names (a file or postgres://) at ADDR
      (default $PORT on all interfaces, else 127.0.0.1:8787).
      MISSION_BUS_TOKENS is a JSON object of principal to bearer token: a
      user (ana) acts as ana and ana/*, an agent (ana/captain) as itself, and
      "*" as anyone. While up it sends due schedules every second.
      MISSION_WAKE is a shell command run after a post, edit, delete or
      reaction, with $1 "person" or "agent" for who wrote; runs coalesce.
      With MISSION_SLACK_SIGNING_SECRET and MISSION_SLACK_BOT_TOKEN it takes
      Slack's Events API at POST /slack/events.
`

func cmdServe(a Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		return emit(map[string]string{"usage": serveHelp}, nil)
	}
	for k := range a.Flags {
		if k != "listen" && k != "json" {
			return emit(nil, mission.Problem("usage", "serve does not take --%s; use mission serve [--listen ADDR]", k))
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := runServe(ctx, a)
	if ctx.Err() != nil && (err == nil || errors.Is(err, http.ErrServerClosed)) {
		return 0
	}
	return emit(nil, err)
}

func serveAddr(a Args) string {
	if addr := a.Get("listen"); addr != "" {
		return addr
	}
	if port := os.Getenv("PORT"); port != "" {
		return ":" + port
	}
	return "127.0.0.1:8787"
}

func runServe(ctx context.Context, a Args) error {
	var tokens map[string]string
	if err := json.Unmarshal([]byte(os.Getenv("MISSION_BUS_TOKENS")), &tokens); err != nil || len(tokens) == 0 {
		return mission.Problem("usage", `set MISSION_BUS_TOKENS to a JSON object such as {"ana": "<token>"}`)
	}
	store, err := openDirectBus(ctx, "serve")
	if err != nil {
		return missions.BusError(err)
	}
	defer store.Close()
	w := &wake.Waker{}
	if hook := os.Getenv("MISSION_WAKE"); hook != "" {
		w.Run = func(kind string) ([]byte, error) {
			return combinedOutput(osproc.Starter{}, "sh", "-c", hook, "wake", kind)
		}
	}
	mux := http.NewServeMux()
	mux.Handle("/", &httpbus.Handler{Backend: store, Tokens: tokens, Wake: w.Wake})
	if secret := os.Getenv("MISSION_SLACK_SIGNING_SECRET"); secret != "" {
		client, err := slackWebClient()
		if err != nil {
			return err
		}
		bridge, err := newSlackBridge(ctx, store, a, client)
		if err != nil {
			return err
		}
		mux.Handle("/slack/events", slack.Events{Secret: secret,
			OnMessage: func(ctx context.Context, m slack.Message) error {
				err := bridge.Inbound(ctx, m)
				w.Wake("")
				return err
			},
			OnReaction: func(ctx context.Context, r slack.Reaction) error { return bridge.InboundReaction(ctx, r) }})
	}
	ln, err := net.Listen("tcp", serveAddr(a))
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "mission serve: listening on http://%s\n", ln.Addr())
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	go wake.SendDueEvery(ctx, store, time.Second, w)
	return srv.Serve(ln)
}

func combinedOutput(procs proc.Starter, argv ...string) ([]byte, error) {
	var out bytes.Buffer
	p, err := procs.Start(context.Background(), proc.Spec{Argv: argv, Stdout: &out, Stderr: &out})
	if err == nil {
		err = p.Wait()
	}
	return out.Bytes(), err
}
