package github

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/ports/tracker/trackertest"
)

func recorded(t *testing.T, serve func(string, http.ResponseWriter, *http.Request)) *Tracker {
	t.Helper()
	t.Setenv("GITHUB_TOKEN", "test-token")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, ok := strings.CutPrefix(r.URL.Path, "/repos/example/demo")
		if !ok || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected repository or credentials for %s", r.URL)
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		serve(r.Method+" "+path, w, r)
	}))
	t.Cleanup(s.Close)
	return &Tracker{Repo: "example/demo", BaseURL: s.URL}
}

func TestGitHubConformance(t *testing.T) {
	store, err := vaultfs.Open(t.TempDir(), vaultfs.WithLockDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddRepo("dotfiles", t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/define.json")
	if err != nil {
		t.Fatal(err)
	}
	var tape []struct {
		Request  string
		Status   int
		Response json.RawMessage
	}
	if err := json.Unmarshal(data, &tape); err != nil {
		t.Fatal(err)
	}
	client := recorded(t, func(request string, w http.ResponseWriter, r *http.Request) {
		if len(tape) == 0 || tape[0].Request != request {
			t.Errorf("unexpected request %s", request)
			w.WriteHeader(400)
			return
		}
		entry := tape[0]
		tape = tape[1:]
		if request == "POST /issues" {
			var issue struct{ Body string }
			if err := json.NewDecoder(r.Body).Decode(&issue); err != nil {
				t.Error(err)
			}
			for _, label := range []string{"team.area", "infra", "tools", "qa", "custom/flag", "custom/size", "a=b"} {
				if !strings.Contains(issue.Body, label) {
					t.Errorf("missing label text %s in %s", label, issue.Body)
				}
			}
		}
		w.WriteHeader(entry.Status)
		w.Write(entry.Response)
	})
	client.Reader = store
	trackertest.Run(t, client, store.Create)
	if len(tape) != 0 {
		t.Fatalf("missing request %s", tape[0].Request)
	}
}
