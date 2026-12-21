package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
)

func isolateHome(dir string) {
	for _, key := range []string{"GOCACHE", "GOMODCACHE", "GOPATH", "GOENV"} {
		if os.Getenv(key) != "" {
			continue
		}
		if out, err := exec.Command("go", "env", key).Output(); err == nil {
			os.Setenv(key, strings.TrimSpace(string(out)))
		}
	}
	os.Setenv("HOME", filepath.Join(dir, "home"))
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
}

func fileBus(t *testing.T) (string, *sqlitebus.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bus.db")
	s, err := openSQLite(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return path, s
}

func remoteBus(t *testing.T, b httpbus.Backend, tokens map[string]string) string {
	t.Helper()
	srv := httptest.NewServer(&httpbus.Handler{Backend: b, Tokens: tokens})
	t.Cleanup(srv.Close)
	return srv.URL
}

func writeRemoteEnv(t *testing.T, body string) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := httpbus.RemoteEnvPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTestsNeverSeeTheRealConfig(t *testing.T) {
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME"} {
		if got := os.Getenv(key); !strings.HasPrefix(got, ledgerBuild.dir+string(filepath.Separator)) {
			t.Errorf("%s = %q, want it under the test's temporary dir %s", key, got, ledgerBuild.dir)
		}
	}
}

func TestBusLocationPrefersTheEnvironmentThenRemoteEnvThenTheLocalFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := writeRemoteEnv(t, "export MISSION_BUS='https://bus.example'\nMISSION_BUS_TOKEN=tok\n")

	t.Setenv("MISSION_BUS", "/explicit/bus.db")
	if got, err := busLocation(); err != nil || got != "/explicit/bus.db" {
		t.Fatalf("with MISSION_BUS set: %q, %v", got, err)
	}

	t.Setenv("MISSION_BUS", "")
	if got, err := busLocation(); err != nil || got != "https://bus.example" {
		t.Fatalf("with remote.env: %q, %v", got, err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got, err := busLocation(); err != nil || got != filepath.Join(home, ".local", "state", "mission", "bus.db") {
		t.Fatalf("after deleting remote.env: %q, %v", got, err)
	}
}

func TestRemoteEnvAloneReachesTheRemoteBus(t *testing.T) {
	_, s := fileBus(t)
	url := remoteBus(t, s, map[string]string{"ana": "file-token"})
	writeRemoteEnv(t, "MISSION_BUS="+url+"\nMISSION_BUS_TOKEN=file-token\n")
	t.Setenv("MISSION_BUS", "")
	t.Setenv("MISSION_BUS_TOKEN", "")

	b, err := openBus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, ok := b.(*httpbus.Client); !ok {
		t.Fatalf("openBus = %T, want the remote client", b)
	}
	if _, err := b.Head(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAPlaceholderTokenIsSentForTheProxyToReplace(t *testing.T) {
	_, s := fileBus(t)
	h := &httpbus.Handler{Backend: s, Tokens: map[string]string{"ana/cloud": "real-token"}}
	seen := ""
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		r.Header.Set("Authorization", "Bearer real-token")
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MISSION_BUS", proxy.URL)
	t.Setenv("MISSION_BUS_TOKEN", "proxy-injected")

	b, err := openBus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := b.Head(context.Background()); err != nil {
		t.Fatal(err)
	}
	if seen != "Bearer proxy-injected" {
		t.Fatalf("the proxy saw Authorization %q", seen)
	}
}

func TestRemoteEnvNamesTheBusUserWhenTheLoginDiffers(t *testing.T) {
	_, s := fileBus(t)
	url := remoteBus(t, s, map[string]string{"ana": "file-token"})
	writeRemoteEnv(t, "MISSION_BUS="+url+"\nMISSION_BUS_TOKEN=file-token\nMISSION_USER=ana\n")
	t.Setenv("MISSION_BUS", "")
	t.Setenv("MISSION_BUS_TOKEN", "")
	t.Setenv("MISSION_USER", "")
	t.Setenv("MISSION_ACTOR", "")

	if m := busOK(t, "laptop-login", "post", "general", "hello from the laptop").Data.Message; m.Author != "ana" {
		t.Fatalf("a post through remote.env from login laptop-login was by %q, want ana", m.Author)
	}

	t.Setenv("MISSION_USER", "")
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "local.db"))
	if err := remoteUser(); err != nil || os.Getenv("MISSION_USER") != "" {
		t.Fatalf("an explicit MISSION_BUS took remote.env's user: %q, %v", os.Getenv("MISSION_USER"), err)
	}
}
