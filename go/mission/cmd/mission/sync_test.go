package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

func TestGitHubRunOnceMirrorsARepo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghp_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/acme/app/issues":
			fmt.Fprint(w, `[{"number":3,"title":"Docs typo","state":"open","html_url":"https://github.com/acme/app/issues/3","user":{"login":"octocat"},"updated_at":"2026-12-15T00:00:00Z"}]`)
		case "/repos/acme/app/issues/3/comments":
			fmt.Fprint(w, `[{"id":11,"body":"confirmed","user":{"login":"hubot"}}]`)
		default:
			fmt.Fprint(w, `[]`)
		}
	}))
	defer srv.Close()
	config := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(config, "mission"), 0o755))
	must(t, os.WriteFile(filepath.Join(config, "mission", "github.yaml"), []byte("repos:\n  - {repo: acme/app, channel: github/app}\n"), 0o600))
	busPath := filepath.Join(t.TempDir(), "bus.db")
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("MISSION_BUS", busPath)
	t.Setenv("GITHUB_API_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "ghp_test")
	if env := runCLI(t, "--json", "github", "run", "--once"); !env.OK {
		t.Fatalf("mission github run --once: %+v", env.Error)
	}
	store, err := sqlitebus.Open(context.Background(), busPath)
	must(t, err)
	defer store.Close()
	ms, err := store.Read(context.Background(), bus.ReadFilter{Channel: "github/app"})
	must(t, err)
	if len(ms) != 2 || !strings.HasPrefix(ms[0].Text, "Issue #3: Docs typo") || ms[0].Labels["state"] != "open" || ms[1].Text != "confirmed" {
		t.Fatalf("mirrored %+v", ms)
	}
}

func TestSyncCommandsNeedEnvTokens(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("LINEAR_API_KEY", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for argv, want := range map[string]string{"github run": "GITHUB_TOKEN", "linear run": "LINEAR_API_KEY", "sync run": "no slack.yaml", "sync run --once": "use mission sync run"} {
		env := runCLI(t, append([]string{"--json"}, strings.Fields(argv)...)...)
		if env.OK || env.Error.Code != "usage" || !strings.Contains(env.Error.Message, want) {
			t.Fatalf("mission %s: %+v", argv, env.Error)
		}
	}
}
