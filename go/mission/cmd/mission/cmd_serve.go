package main

import (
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
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/clock"
)

const serveHelp = `Serve the bus over HTTP (the remote bus that MISSION_BUS=https://... reaches):
  mission serve [--listen ADDR]
      Serves the store MISSION_BUS names (a file or postgres://) at ADDR
      (default $PORT on all interfaces, else 127.0.0.1:8787).
      MISSION_BUS_TOKENS is a JSON object of principal to bearer token: a
      user (ana) acts as ana and ana/*, an agent (ana/captain) as itself, and
      "*" as anyone. While up it sends due schedules every second, reads
      missions from GitHub and Linear when it starts, and again every minute.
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
		return ledger.BusError(err)
	}
	defer store.Close()
	ln, err := net.Listen("tcp", serveAddr(a))
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "mission serve: listening on http://%s\n", ln.Addr())
	srv := &http.Server{Handler: &httpbus.Handler{Backend: store, Tokens: tokens, Trackers: linearProjects{store}}, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	go sendDueEvery(ctx, store, time.Second)
	go followTrackers(ctx, statePath(a), store, 10*time.Second, true, reportRefresh)
	return srv.Serve(ln)
}

func sendDueEvery(ctx context.Context, s bus.Store, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := s.SendDue(ctx, clock.Now()); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "mission serve: schedules:", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
