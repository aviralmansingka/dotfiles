package loginsock

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func state(t *testing.T) string {
	dir, err := os.MkdirTemp("", "ls")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func ask(state, body string) (int, string, error) {
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", Path(state))
	}}}
	r, err := c.Post("http://logins/", "application/json", strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	defer r.Body.Close()
	var out json.RawMessage
	json.NewDecoder(r.Body).Decode(&out)
	return r.StatusCode, string(out), nil
}

func TestServeHandsLoginsOverAPrivateSocketAndKeepsNoneOnDisk(t *testing.T) {
	dir := state(t)
	expires := time.Date(2026, 12, 25, 19, 0, 0, 0, time.UTC)
	issue := func(_ context.Context, a Ask) (Login, error) {
		if a.Channel == "private" {
			return Login{}, errors.New("github token: no")
		}
		return Login{Env: map[string]string{"GH_TOKEN": "ghs_" + a.Actor}, Expires: expires}, nil
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if err := Serve(ctx, dir, issue); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Dir(Path(dir)))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("socket directory %v %v", info, err)
	}
	for body, want := range map[string]struct {
		status int
		text   string
	}{
		`{"actor":"captain-x","channel":"m/dotfiles/x"}`: {200, `{"env":{"GH_TOKEN":"ghs_captain-x"},"expires":"2026-12-25T19:00:00Z"}`},
		`{"actor":"captain-x","channel":"private"}`:      {502, `{"error":"github token: no"}`},
		`{"actor":"captain-x"}`:                          {400, `{"error":"want POST {actor, channel}"}`},
	} {
		if status, text, err := ask(dir, body); err != nil || status != want.status || text != want.text {
			t.Errorf("%s: %d %s %v", body, status, text, err)
		}
	}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d.Type().IsRegular() {
			t.Errorf("left %s on disk", p)
		}
		return err
	})
}

func TestAStoppedServerLeavesItsSocketUntilTheNextOneTakesItOver(t *testing.T) {
	dir := state(t)
	first, stop := context.WithCancel(context.Background())
	issue := func(context.Context, Ask) (Login, error) { return Login{}, nil }
	if err := Serve(first, dir, issue); err != nil {
		t.Fatal(err)
	}
	stop()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, _, err := ask(dir, `{"channel":"general"}`); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still answering")
		}
	}
	if _, err := os.Lstat(Path(dir)); err != nil {
		t.Fatalf("panes would take a stopped dispatcher for one with no logins: %v", err)
	}
	second, stop := context.WithCancel(context.Background())
	defer stop()
	if err := Serve(second, dir, issue); err != nil {
		t.Fatal(err)
	}
	if status, _, err := ask(dir, `{"channel":"general"}`); err != nil || status != 200 {
		t.Fatalf("%d %v", status, err)
	}
	if err := Withdraw(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(Path(dir)); !os.IsNotExist(err) {
		t.Fatal("withdrawn logins are still offered")
	}
}
