package sqlitebus

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus/bustest"
)

func TestOldDelegationsAreStillAcknowledged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	ctx := context.Background()
	before := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "delegations_to_many") })
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for i, q := range append([]string{schemaVersionTable}, migrations[:before]...) {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if _, err := db.ExecContext(ctx, `INSERT INTO schema_version VALUES (?, 'x')`, i); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.ExecContext(ctx, bustest.OldDelegation); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s := open(t, path)
	bustest.RunOldDelegation(t, s, s)
}
