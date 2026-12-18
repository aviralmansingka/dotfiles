package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/slack"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/bus"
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

func cmdServe(a platform.Args, parseErr error) int {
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

func serveAddr(a platform.Args) string {
	if addr := a.Get("listen"); addr != "" {
		return addr
	}
	if port := os.Getenv("PORT"); port != "" {
		return ":" + port
	}
	return "127.0.0.1:8787"
}

func runServe(ctx context.Context, a platform.Args) error {
	var tokens map[string]string
	if err := json.Unmarshal([]byte(os.Getenv("MISSION_BUS_TOKENS")), &tokens); err != nil || len(tokens) == 0 {
		return mission.Problem("usage", `set MISSION_BUS_TOKENS to a JSON object such as {"ana": "<token>"}`)
	}
	store, err := openDirectBus(ctx, "serve")
	if err != nil {
		return busCLIError(err)
	}
	defer store.Close()
	w := &waker{cmd: os.Getenv("MISSION_WAKE")}
	mux := http.NewServeMux()
	mux.Handle("/", &httpbus.Handler{Backend: store, Tokens: tokens, Wake: w.wake})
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
				w.wake("")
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
	go sendDueEvery(ctx, store, time.Second, w)
	return srv.Serve(ln)
}

func sendDueEvery(ctx context.Context, s bus.Store, every time.Duration, w *waker) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := s.SendDue(ctx, platform.Now()); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "mission serve: schedules:", err)
		} else if n > 0 {
			w.wake("")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// waker runs MISSION_WAKE after writes. A wake during a run queues one more
// run; "person" outranks "agent" because only a person's post can need dispatch.
type waker struct {
	cmd     string
	mu      sync.Mutex
	running bool
	pending string
}

func (w *waker) wake(actor string) {
	if w.cmd == "" {
		return
	}
	kind := "person"
	if bus.IsAgent(actor) {
		kind = "agent"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running {
		if w.pending != "person" {
			w.pending = kind
		}
		return
	}
	w.running = true
	go w.run(kind)
}

func (w *waker) run(kind string) {
	for {
		out, err := exec.Command("sh", "-c", w.cmd, "wake", kind).CombinedOutput()
		if err != nil {
			fmt.Fprintf(os.Stderr, "mission serve: MISSION_WAKE: %v: %s\n", err, out)
		}
		w.mu.Lock()
		kind, w.pending = w.pending, ""
		if kind == "" {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
	}
}
