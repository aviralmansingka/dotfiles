package sqlitebus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// TestPortConformance runs the bus port suite against a temporary file. The
// second handle is a separate Open, so its connections share only the file.
func TestPortConformance(t *testing.T) {
	bustest.Run(t, func(t *testing.T) (bus.Store, func(*testing.T) bus.Store) {
		path := filepath.Join(t.TempDir(), "bus.db")
		return open(t, path), func(t *testing.T) bus.Store { return open(t, path) }
	})
}

func TestOpenCreatesDirectoryInWALModeWithBusyTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state", "bus.db")
	s := open(t, path)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var mode string
	var timeout int
	if err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&timeout); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" || timeout != int(BusyTimeout.Milliseconds()) {
		t.Fatalf("journal_mode = %q, busy_timeout = %d", mode, timeout)
	}
}

func TestMigrationsAreForwardOnlyAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	ctx := context.Background()
	s := open(t, path)
	if v, err := s.SchemaVersion(ctx); err != nil || v != len(migrations) {
		t.Fatalf("version = %d, %v", v, err)
	}
	s.Close()
	// Reopening applies nothing twice.
	s = open(t, path)
	var rows int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version`).Scan(&rows); err != nil || rows != len(migrations) {
		t.Fatalf("schema_version rows = %d, %v", rows, err)
	}
	// A store from a newer build is refused, not downgraded.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_version(version, applied_at) VALUES (?, 'x')`, len(migrations)+1); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(ctx, path); !errors.Is(err, bus.ErrSchemaTooNew) {
		t.Fatalf("newer schema: %v", err)
	}
}

func TestDefaultPath(t *testing.T) {
	t.Setenv("MISSION_BUS", "/tmp/x/bus.db")
	if p, _ := DefaultPath(); p != "/tmp/x/bus.db" {
		t.Fatalf("MISSION_BUS path = %q", p)
	}
	home := t.TempDir()
	t.Setenv("MISSION_BUS", "")
	t.Setenv("HOME", home)
	p, err := DefaultPath()
	if err != nil || p != filepath.Join(home, ".local", "state", "mission", "bus.db") {
		t.Fatalf("default path = %q, %v", p, err)
	}
	if strings.Contains(p, "vault") {
		t.Fatalf("bus path points into the vault: %s", p)
	}
}

func TestPostIsAtomic(t *testing.T) {
	// A failing insert inside Post leaves no channel, actor, or message behind.
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	ctx := context.Background()
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER boom BEFORE INSERT ON labels BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "x", Labels: map[string]string{"k": "v"}}); err == nil {
		t.Fatal("post succeeded through the trigger")
	}
	for _, table := range []string{"messages", "channels", "actors", "follows"} {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s rows = %d, %v", table, n, err)
		}
	}
}
