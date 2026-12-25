package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"

	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/linearoauth"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/grant"
)

const DefaultLinearRedirect = "http://localhost:8719/callback"

func linearClient() *linearoauth.Client {
	return &linearoauth.Client{
		ID: os.Getenv("MISSION_LINEAR_CLIENT_ID"), Secret: os.Getenv("MISSION_LINEAR_CLIENT_SECRET"),
		AuthorizeURL: os.Getenv("MISSION_LINEAR_AUTHORIZE_URL"), TokenURL: os.Getenv("MISSION_LINEAR_TOKEN_URL"), API: os.Getenv("MISSION_LINEAR_API_URL"),
	}
}

func cmdLinearLogin(a Args) int {
	if len(a.Pos) != 2 || len(a.Flags) > 0 {
		return emit(nil, mission.Problem("usage", "mission linear login takes no arguments"))
	}
	c := linearClient()
	if c.ID == "" || c.Secret == "" {
		return emit(nil, mission.Problem("usage", "set MISSION_LINEAR_CLIENT_ID and MISSION_LINEAR_CLIENT_SECRET; scripts/mission-cloud linear does"))
	}
	if term.IsTerminal(os.Stdout.Fd()) {
		return emit(nil, mission.Problem("usage", "mission linear login prints the refresh token for a pipe, never a terminal; run scripts/mission-cloud linear"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	redirect := cmp.Or(os.Getenv("MISSION_LINEAR_REDIRECT"), DefaultLinearRedirect)
	tokens, who, err := linearLogin(ctx, c, redirect, func(link string) {
		fmt.Fprintf(os.Stderr, "Open this link, signed in to Linear as a workspace admin, and approve the app:\n\n  %s\n\nWaiting for Linear to redirect to %s …\n", link, redirect)
	})
	if err != nil {
		return emit(nil, err)
	}
	fmt.Fprintf(os.Stderr, "mission linear: authorized the app in %s (scopes %s); the access token lasts until %s\n", who, tokens.Scope, tokens.Expires.UTC().Format(time.RFC3339))
	if teams, err := c.Teams(ctx, tokens.Access); err == nil {
		fmt.Fprintf(os.Stderr, "mission linear: the app can reach the teams %s; limit it under https://linear.app/settings/applications\n", strings.Join(teams, ", "))
	}
	fmt.Printf("MISSION_LINEAR_REFRESH_TOKEN=%s\n", tokens.Refresh)
	return 0
}

func linearLogin(ctx context.Context, c *linearoauth.Client, redirect string, show func(string)) (linearoauth.Tokens, string, error) {
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") || u.Port() == "" {
		return linearoauth.Tokens{}, "", mission.Problem("usage", "MISSION_LINEAR_REDIRECT must be http://localhost:PORT/PATH, the callback registered on the OAuth app")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+u.Port())
	if err != nil {
		return linearoauth.Tokens{}, "", fmt.Errorf("listen for the callback on %s: %w", u.Host, err)
	}
	verifier, challenge := linearoauth.Verifier()
	raw := make([]byte, 16)
	rand.Read(raw)
	state := hex.EncodeToString(raw)
	codes := make(chan string, 1)
	failed := make(chan error, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != cmp.Or(u.Path, "/") {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		switch {
		case q.Get("state") != state:
			http.Error(w, "state does not match this login", http.StatusBadRequest)
			return
		case q.Get("error") != "":
			io.WriteString(w, "Linear refused: "+q.Get("error")+". Return to the terminal.\n")
			select {
			case failed <- fmt.Errorf("linear refused the authorization: %s", q.Get("error")):
			default:
			}
			return
		case q.Get("code") == "":
			http.Error(w, "no code", http.StatusBadRequest)
			return
		}
		io.WriteString(w, "Linear authorized mission. Return to the terminal.\n")
		select {
		case codes <- q.Get("code"):
		default:
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	show(c.Authorize(redirect, state, challenge))
	var code string
	select {
	case code = <-codes:
	case err := <-failed:
		return linearoauth.Tokens{}, "", err
	case <-ctx.Done():
		return linearoauth.Tokens{}, "", errors.New("no callback from Linear before the login timed out")
	}
	tokens, err := c.Exchange(ctx, code, redirect, verifier)
	if err != nil {
		return linearoauth.Tokens{}, "", err
	}
	who, err := c.Viewer(ctx, tokens.Access)
	return tokens, who, err
}

func linearConfigured() bool {
	for _, k := range []string{"MISSION_LINEAR_CLIENT_ID", "MISSION_LINEAR_CLIENT_SECRET", "MISSION_LINEAR_REFRESH_TOKEN", "MISSION_LINEAR_STATE_KEY"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

func linearIssuer(v grant.Vault) (grant.Issuer, error) {
	if !linearConfigured() {
		return nil, nil
	}
	c := linearClient()
	seed, key := os.Getenv("MISSION_LINEAR_REFRESH_TOKEN"), os.Getenv("MISSION_LINEAR_STATE_KEY")
	if c.ID == "" || c.Secret == "" || key == "" {
		return nil, mission.Problem("usage", "Linear needs MISSION_LINEAR_CLIENT_ID, MISSION_LINEAR_CLIENT_SECRET and MISSION_LINEAR_STATE_KEY together")
	}
	k, err := linearoauth.ParseStateKey(key)
	if err != nil {
		return nil, mission.Problem("usage", "%v", err)
	}
	if v == nil {
		return nil, mission.Problem("usage", "Linear refresh tokens rotate, so they need the bus database: set MISSION_LINEAR_STATE to a postgres:// URL or a bus file")
	}
	return &linearoauth.Issuer{Client: c, Vault: v, Key: k, Seed: seed}, nil
}

func linearVault(ctx context.Context) (grant.Vault, func(), error) {
	loc := os.Getenv("MISSION_LINEAR_STATE")
	if loc == "" {
		var err error
		if loc, err = busLocation(); err != nil {
			return nil, func() {}, err
		}
	}
	switch {
	case httpbus.IsURL(loc):
		return nil, func() {}, nil
	case pgbus.IsURL(loc):
		s, err := openPostgres(ctx, loc)
		if err != nil {
			return nil, func() {}, err
		}
		return s, func() { s.Close() }, nil
	}
	s, err := openSQLite(ctx, loc)
	if err != nil {
		return nil, func() {}, err
	}
	return s, func() { s.Close() }, nil
}
