package sqlitebus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(context.Background(), path, blobstore.Dir(path+".files"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestTwoDispatchersNeverTakeOneJob(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	bustest.RunDispatchRace(t, s, s, s)
}

func TestDispatchScope(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	bustest.RunDispatchScope(t, s, s)
}

func TestCommanderConversation(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	bustest.RunCommanderConversation(t, s, s)
}

func TestThreadReplies(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	bustest.RunThreadReplies(t, s, s)
}

func TestCommanderReport(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	bustest.RunCommanderReport(t, s, s)
}

func TestMissionAddressee(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	bustest.RunMissionAddressee(t, s, s)
}

func TestLiveCaptain(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	bustest.RunLiveCaptain(t, s, s)
}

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
	s = open(t, path)
	var rows int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version`).Scan(&rows); err != nil || rows != len(migrations) {
		t.Fatalf("schema_version rows = %d, %v", rows, err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_version(version, applied_at) VALUES (?, 'x')`, len(migrations)+1); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(ctx, path, blobstore.Dir(path+".files")); !errors.Is(err, bus.ErrSchemaTooNew) {
		t.Fatalf("newer schema: %v", err)
	}
}

func TestCursorWithGap(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	ctx := context.Background()
	in := bus.PostInput{Channel: "c", Author: "ana", Text: "first"}
	first, err := s.Post(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	gap := first.Message.ID + 10
	if _, err := s.db.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = ? WHERE name = 'messages'`, gap); err != nil {
		t.Fatal(err)
	}
	in.Text = "after gap"
	second, err := s.Post(ctx, in)
	if err != nil || second.Message.ID <= gap {
		t.Fatalf("post after gap: %+v, %v", second, err)
	}
	got, err := s.Read(ctx, bus.ReadFilter{After: first.Message.ID, Limit: 1})
	if err != nil || len(got) != 1 || got[0].ID != second.Message.ID {
		t.Fatalf("read after gap: %+v, %v", got, err)
	}
	if h, err := s.Wait(ctx, first.Message.ID); err != nil || h != second.Message.ID {
		t.Fatalf("wait across gap = %d, %v", h, err)
	}
}

func TestMentionsForeignKey(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	ctx := context.Background()
	p, err := s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO mentions(message, actor) VALUES (?, 'unseen')`, p.Message.ID); err == nil {
		t.Fatal("foreign key accepted a mention of an unseen actor")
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

func TestHeartbeatKeepsTheLatestBeatPerRun(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	if _, ok, err := s.LastBeat(ctx, "attempt-a"); ok || err != nil {
		t.Fatalf("no beat yet: %v %v", ok, err)
	}
	first := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{first, first.Add(time.Minute)} {
		if err := s.Beat(ctx, "attempt-a", at); err != nil {
			t.Fatal(err)
		}
	}
	got, ok, err := s.LastBeat(ctx, "attempt-a")
	if err != nil || !ok || !got.Equal(first.Add(time.Minute)) {
		t.Fatalf("last beat %v %v %v", got, ok, err)
	}
}

func TestTypingExpiresWithoutAWrite(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	ctx := context.Background()
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at }
	if err := s.Typing(ctx, "ana", "c", 0); err != nil {
		t.Fatal(err)
	}
	at = at.Add(bus.TypingTTL - time.Millisecond)
	if got, err := s.Typers(ctx); err != nil || len(got) != 1 || !got[0].Until.Equal(at.Add(time.Millisecond)) {
		t.Fatalf("typers before expiry = %+v, %v", got, err)
	}
	at = at.Add(time.Millisecond)
	if got, err := s.Typers(ctx); err != nil || len(got) != 0 {
		t.Fatalf("typers at expiry = %+v, %v", got, err)
	}
	if err := s.Typing(ctx, "bo", "c", 0); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM typing`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("typing rows = %d, %v; the expired one should be gone", rows, err)
	}
}
