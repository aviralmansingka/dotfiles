package httpbus

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

func remote(t *testing.T, base, token string) missionstest.Stores {
	c := client(t, base, token)
	return missionstest.Stores{Missions: c, Outbox: c, Repos: c}
}

func TestMissionsConformanceOverSQLite(t *testing.T) {
	missionstest.Run(t, func(t *testing.T) (missionstest.Stores, func(*testing.T) missionstest.Stores) {
		base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil)
		return remote(t, base, "admin-token"), func(t *testing.T) missionstest.Stores { return remote(t, base, "admin-token") }
	})
}

func TestMissionsConformanceOverPostgres(t *testing.T) {
	missionstest.Run(t, func(t *testing.T) (missionstest.Stores, func(*testing.T) missionstest.Stores) {
		s, err := pgbus.Open(context.Background(), pgbus.ScratchURL(t), blobstore.Dir(t.TempDir()), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		base := serve(t, s, nil)
		return remote(t, base, "admin-token"), func(t *testing.T) missionstest.Stores { return remote(t, base, "admin-token") }
	})
}

func TestOnlyTheAdminDrivesTheMissionOutbox(t *testing.T) {
	base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), &Handler{Tokens: map[string]string{Admin: "admin-token", "ana": "ana-token"}})
	ana := client(t, base, "ana-token")
	ctx := context.Background()
	d, err := missions.Encode(missionstest.HarnessSmoke())
	if err != nil {
		t.Fatal(err)
	}
	if err := ana.CreateMission(ctx, d, []missions.Outbound{{Event: mission.PendingSync{ID: "define", Kind: "define"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ana.ClaimOutbox(ctx, 1, time.Minute); !errors.Is(err, bus.ErrForbidden) {
		t.Fatalf("claim: %v", err)
	}
	if err := ana.AckOutbox(ctx, d.Handle, "define", nil); !errors.Is(err, bus.ErrForbidden) {
		t.Fatalf("ack: %v", err)
	}
	if err := ana.RetryOutbox(ctx, d.Handle, "define", time.Now(), "x"); !errors.Is(err, bus.ErrForbidden) {
		t.Fatalf("retry: %v", err)
	}
	if q, err := ana.Outbox(ctx, d.Handle); err != nil || len(q) != 1 {
		t.Fatalf("outbox = %+v, %v", q, err)
	}
}
