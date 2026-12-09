package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/adapters/checks"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func openApp(t *testing.T, vault string) (*App, error) {
	t.Helper()
	store, e := vaultfs.Open(vault)
	if e != nil {
		return nil, e
	}
	return newApp(store, checks.New(), hostCatalog{}, gitworktree.Workspace{}, "mission"), nil
}

func fixture(t *testing.T) (*App, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.addRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	m := mission.Mission{Repo: "dotfiles", Slug: "test-mission", Title: "Test mission", Goal: "Preserve execution evidence", Kind: "research", Steps: []mission.Step{{Title: "Inspect", Output: "result.md"}, {Title: "Propose", Output: "proposal.md"}}, Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Proceed?"}}}
	r, e := s.create(m)
	must(t, e)
	return s, r.Handle
}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func deskOn(t *testing.T, s *App, handle string) *desk {
	t.Helper()
	m := newDesk(s)
	m.refresh()
	selectHandle(t, m, handle)
	return m
}

func selectHandle(t *testing.T, m *desk, handle string) {
	t.Helper()
	r, e := m.store.load(handle)
	must(t, e)
	for i, f := range deskFilters {
		if !f.Match(r) {
			continue
		}
		m.setFilter(i)
		for j, v := range m.view {
			if v.Handle == handle {
				m.selected = j
				return
			}
		}
	}
	t.Fatalf("no filter holds %s (status %s)", handle, r.State.Status)
}

func wantCode(t *testing.T, e error, code string) {
	t.Helper()
	d, ok := e.(*mission.DomainError)
	if !ok || d.Code != code {
		t.Fatalf("want error %s, got %v", code, e)
	}
}

func claimTest(t *testing.T, s *App, h string) mission.Claim {
	t.Helper()
	c, e := s.claim(h, "", runSpec{Actor: "scout", SessionID: "session-test"})
	must(t, e)
	return c
}

func result(t *testing.T, s *App, c mission.Claim, text string) {
	t.Helper()
	must(t, platform.AtomicWrite(s.Artifacts(c), []byte(text)))
}

func piFixture(t *testing.T) (*App, string, mission.PiAttachment) {
	t.Helper()
	s, h := fixture(t)
	root := t.TempDir()
	gitFixture(t, root, "init", "-b", "main")
	gitFixture(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "fixture")
	_, e := s.addRepo("dotfiles", root, "")
	must(t, e)
	r, e := s.workspace(h, "", "main", t.TempDir())
	must(t, e)
	p := mission.PiAttachment{SessionID: "pi-session", Cwd: r.State.Runtime.Cwd, Workspace: "repo-workspace", Pane: "repo-workspace:p1", Agent: "scout"}
	// attach resolves symlinks, and macOS's temp dir is one (/var → /private/var),
	// so hand out the resolved path the CLI will record.
	dir, e := filepath.EvalSymlinks(t.TempDir())
	must(t, e)
	p.SessionFile = filepath.Join(dir, "session.jsonl")
	piHeader(t, p)
	return s, h, p
}

func piHeader(t *testing.T, p mission.PiAttachment) {
	t.Helper()
	b, e := json.Marshal(map[string]string{"type": "session", "id": p.SessionID, "cwd": p.Cwd})
	must(t, e)
	must(t, os.WriteFile(p.SessionFile, append(b, 10), 0600))
}
