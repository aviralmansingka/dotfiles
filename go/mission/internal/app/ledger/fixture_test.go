package ledger

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/git"
	"mission.local/prototype/internal/ports/missions"
)

var stubExe string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mission-app-")
	if err != nil {
		panic(err)
	}
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); strings.HasPrefix(key, "MISSION_") && key != "MISSION_TEST_POSTGRES" && key != "MISSION_TEST_S3" {
			os.Unsetenv(key)
		}
	}
	if os.Getenv("USER") == "" {
		os.Setenv("USER", "mission-test")
	}
	os.Setenv("MISSION_BUS", filepath.Join(dir, "bus.db"))
	stubExe = filepath.Join(dir, "mission")
	if err := os.WriteFile(stubExe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func openSQLite(ctx context.Context, path string) (*sqlitebus.Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return sqlitebus.Open(ctx, path, blobstore.Dir(abs+".files"))
}

type testBus struct {
	once  sync.Once
	store *sqlitebus.Store
	err   error
}

func (b *testBus) open() (*sqlitebus.Store, error) {
	b.once.Do(func() { b.store, b.err = openSQLite(context.Background(), os.Getenv("MISSION_BUS")) })
	return b.store, b.err
}

func (b *testBus) bus() (bus.Store, error) {
	st, e := b.open()
	if e != nil {
		return nil, e
	}
	return st, nil
}

func (b *testBus) Beat(run string, at time.Time) error {
	st, e := b.open()
	if e != nil {
		return e
	}
	return st.Beat(context.Background(), run, at)
}

func (b *testBus) LastBeat(run string) (time.Time, bool, error) {
	st, e := b.open()
	if e != nil {
		return time.Time{}, false, e
	}
	return st.LastBeat(context.Background(), run)
}

type testApp struct {
	Records   Records
	Repos     missions.Registry
	Files     artifacts.Files
	Outbox    Outbox
	Checkouts git.Checkouts
	Refs      git.Refs
	Host      git.Host
	Tracked   func(mission.Repo) bool
	Push      func(string) error
	Beats     bus.Heartbeats
	Bus       func() (bus.Store, error)
	Exe       string
	BeatEvery time.Duration
	Version   func() string
	Writer    string
	*Ledger
}

func newApp(store *missionstore.Store, writer string) *testApp {
	b := &testBus{}
	git := gitworktree.Catalog{}
	s := &testApp{Records: store, Repos: store, Files: store, Outbox: store, Checkouts: git, Refs: git, Host: git, Beats: b, Bus: b.bus, Exe: stubExe, BeatEvery: 30 * time.Second, Version: func() string { return "test" }, Writer: writer}
	s.wire()
	return s
}

func (s *testApp) wire() {
	s.Ledger = &Ledger{Records: s.Records, Repos: s.Repos, Files: s.Files, Outbox: s.Outbox, Checkouts: s.Checkouts, Refs: s.Refs, Tracked: s.Tracked, Push: s.Push, Bus: s.Bus, Writer: s.Writer}
}

func load(t *testing.T, s *testApp, h string) mission.Record {
	t.Helper()
	r, e := s.Load(h)
	must(t, e)
	return r
}

func openApp(t *testing.T, vault string) (*testApp, error) {
	t.Helper()
	store, e := openStore(t, vault)
	if e != nil {
		return nil, e
	}
	return newApp(store, "mission"), nil
}

func openStore(t *testing.T, vault string) (*missionstore.Store, error) {
	t.Helper()
	v, e := statefs.Open(vault)
	if e != nil {
		return nil, e
	}
	b, e := openSQLite(context.Background(), filepath.Join(v.Root(), "ledger.db"))
	if e != nil {
		return nil, e
	}
	t.Cleanup(func() { b.Close() })
	return &missionstore.Store{Files: v, Format: v, Edits: v, Runtime: b, Queue: b, Registry: b}, nil
}

func fixture(t *testing.T, labels ...mission.Labels) (*testApp, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.addRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	m := mission.Mission{Repo: "dotfiles", Slug: "test-mission", Title: "Test mission", Goal: "Preserve execution evidence", Kind: "research", Steps: []mission.Step{{Title: "Inspect", Output: "result.md", Acceptance: "notes/hello.md holds the line \"hello from S01\"."}, {Title: "Propose", Output: "proposal.md"}}, Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Proceed?"}}}
	if len(labels) > 0 {
		m.Labels = labels[0]
	}
	r, e := s.Create(m)
	must(t, e)
	return s, r.Handle
}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func wantCode(t *testing.T, e error, code string) {
	t.Helper()
	d, ok := e.(*mission.DomainError)
	if !ok || d.Code != code {
		t.Fatalf("want error %s, got %v", code, e)
	}
}

func (s *testApp) mutate(handle string, fn func(*mission.Record) error) (mission.Record, error) {
	return s.Update(handle, fn)
}

func (s *testApp) Artifacts(c mission.Claim) string { return s.Files.Artifacts(c) }

func (s *testApp) addRepo(slug, checkout, remote string) (mission.Repo, error) {
	return s.Repos.AddRepo(slug, checkout, remote)
}
