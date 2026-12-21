package httpbus

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/usage"
	"mission.local/prototype/internal/ports/usage/usagetest"
)

func TestUsageConformanceOverSQLite(t *testing.T) {
	usagetest.Run(t, func(t *testing.T) (usage.Store, func(*testing.T) usage.Store) {
		base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil)
		return client(t, base, "admin-token"), func(t *testing.T) usage.Store { return client(t, base, "admin-token") }
	})
}

func TestUsageConformanceOverPostgres(t *testing.T) {
	usagetest.Run(t, func(t *testing.T) (usage.Store, func(*testing.T) usage.Store) {
		s, err := pgbus.Open(context.Background(), pgbus.ScratchURL(t), blobstore.Dir(t.TempDir()), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		base := serve(t, s, nil)
		return client(t, base, "admin-token"), func(t *testing.T) usage.Store { return client(t, base, "admin-token") }
	})
}

func TestAnAgentRecordsOnlyItsOwnUsage(t *testing.T) {
	base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), &Handler{Tokens: map[string]string{Admin: "admin-token", "ana/captain": "captain-token"}})
	captain := client(t, base, "captain-token")
	ctx := context.Background()
	if err := captain.RecordUsage(ctx, []usage.Turn{usagetest.Turn("ana/captain", "claude", "s1", 0, 0, 1)}); err != nil {
		t.Fatal(err)
	}
	err := captain.RecordUsage(ctx, []usage.Turn{usagetest.Turn("ana/captain", "claude", "s1", 1, 0, 1), usagetest.Turn("ana/trooper-1", "pi", "s2", 0, 0, 1)})
	if !errors.Is(err, bus.ErrForbidden) {
		t.Fatalf("a batch with another actor's turn is refused: %v", err)
	}
	got, err := captain.Usage(ctx, usage.Filter{})
	if err != nil || len(got) != 1 {
		t.Fatalf("only the first turn is recorded and anyone may read: %+v %v", got, err)
	}
}
