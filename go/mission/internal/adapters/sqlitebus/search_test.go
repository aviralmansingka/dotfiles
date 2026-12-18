package sqlitebus

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchMigrationIndexesEarlierMessages(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "bus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fts := -1
	for i, m := range migrations {
		if strings.Contains(m, "CREATE VIRTUAL TABLE messages_fts") {
			fts = i
		}
	}
	for _, m := range migrations[:fts] {
		if _, err := db.ExecContext(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO actors VALUES ('ana', '', 'x', 'x');
INSERT INTO channels VALUES ('ops', 0, 'ana', 'x');
INSERT INTO messages(channel, author, text, created_at) VALUES ('ops', 'ana', 'the canary is green', 'x');`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, migrations[fts]); err != nil {
		t.Fatal(err)
	}
	var snippet string
	err = db.QueryRowContext(ctx, `SELECT snippet(messages_fts, 0, '[', ']', '…', 8) FROM messages_fts WHERE messages_fts MATCH 'canary'`).Scan(&snippet)
	if err != nil || snippet != "the [canary] is green" {
		t.Fatalf("snippet = %q, %v", snippet, err)
	}
}
