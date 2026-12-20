package missions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/checks"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/adapters/pisession"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const successBrief = "# Result\n\n## Outcome\nPassed\n\n## Summary\nSummarize the patch.\n\n## Changes\nAdded a tracked file.\n\n## Evidence\n- https://example.invalid/evidence\n"
const failureBrief = successBrief + "\n## Cause\nThe fixture failed.\n\n## What was tried\nRan the fixture.\n\n## Next time\nCheck the input.\n"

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

type testCatalog struct{ gitworktree.Catalog }

func (testCatalog) SessionHeader(file string) (mission.SessionHeader, error) {
	return pisession.Header(file)
}

type vaultStore struct{ *vaultfs.Store }

func (vaultStore) Write(path string, data []byte) error { return vaultfs.AtomicWrite(path, data) }

func (vaultStore) Markdown(v any, body string) ([]byte, error) { return vaultfs.Markdown(v, body) }

func (vaultStore) ParseMarkdown(data []byte, v any) (string, error) {
	return vaultfs.ParseMarkdown(data, v)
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

func newApp(v Vault, writer string) *App {
	b := &testBus{}
	return &App{Repo: v, Checks: checks.New(), Catalog: testCatalog{}, Worktrees: gitworktree.Workspace{},
		Beats: b, Rex: rexSeam{}, Procs: osproc.Starter{}, Bus: b.bus, Exe: stubExe, BeatEvery: 30 * time.Second, Version: func() string { return "test" }, Writer: writer}
}

func load(t *testing.T, s *App, h string) mission.Record {
	t.Helper()
	r, e := s.Load(h)
	must(t, e)
	return r
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	must(t, e)
	return string(b)
}
