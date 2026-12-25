package loginsock

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type Ask struct {
	Actor   string `json:"actor"`
	Channel string `json:"channel"`
}

type Login struct {
	Env     map[string]string `json:"env"`
	Expires time.Time         `json:"expires,omitzero"`
}

type Issue func(ctx context.Context, a Ask) (Login, error)

const patience = 45 * time.Second

func dir(state string) string { return filepath.Join(state, "logins") }

func Path(state string) string { return filepath.Join(dir(state), "sock") }

func Withdraw(state string) error { return os.RemoveAll(dir(state)) }

func Serve(ctx context.Context, state string, issue Issue) error {
	if err := os.MkdirAll(dir(state), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir(state), 0o700); err != nil {
		return err
	}
	fresh := Path(state) + ".new"
	if err := os.Remove(fresh); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: fresh, Net: "unix"})
	if err != nil {
		return err
	}
	ln.SetUnlinkOnClose(false)
	if err := os.Rename(fresh, Path(state)); err != nil {
		ln.Close()
		return err
	}
	srv := &http.Server{Handler: handler(issue), ReadHeaderTimeout: 5 * time.Second}
	context.AfterFunc(ctx, func() { srv.Close() })
	go srv.Serve(ln)
	return nil
}

func handler(issue Issue) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var a Ask
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&a) != nil || a.Channel == "" {
			answer(w, http.StatusBadRequest, map[string]string{"error": "want POST {actor, channel}"})
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), patience)
		defer cancel()
		l, err := issue(ctx, a)
		if err != nil {
			answer(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		answer(w, http.StatusOK, l)
	})
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
