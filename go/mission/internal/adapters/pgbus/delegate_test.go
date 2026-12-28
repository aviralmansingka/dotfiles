package pgbus

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus/bustest"
)

func TestOldDelegationsAreStillAcknowledged(t *testing.T) {
	dsn := ScratchURL(t)
	ctx := context.Background()
	all := migrations
	before := slices.IndexFunc(all, func(m string) bool { return strings.Contains(m, "DROP CONSTRAINT delegations_source_key") })
	migrations = all[:before]
	t.Cleanup(func() { migrations = all })
	open(t, dsn)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, bustest.OldDelegation); err != nil {
		t.Fatal(err)
	}
	migrations = all
	s := open(t, dsn)
	bustest.RunOldDelegation(t, s, s)
}
