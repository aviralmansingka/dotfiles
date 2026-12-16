package sqlitebus

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestAttachmentBlobsAreDedupedAndReadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	s := open(t, path)
	ctx := context.Background()
	data := []byte("same bytes twice")
	var refs []bus.Attachment
	for _, name := range []string{"a.txt", "b.txt"} {
		p, err := s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: name,
			Attachments: []bus.AttachmentInput{{Name: name, Data: data}}})
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, p.Message.Attachments...)
	}
	if refs[0].ID == refs[1].ID || refs[0].SHA256 != refs[1].SHA256 {
		t.Fatalf("attachments = %+v", refs)
	}
	blobs, err := os.ReadDir(path + ".files")
	if err != nil || len(blobs) != 1 || blobs[0].Name() != refs[0].SHA256 {
		t.Fatalf("blobs = %v, %v; want one named %s", blobs, err, refs[0].SHA256)
	}
	for _, ref := range []string{"2", refs[0].SHA256} {
		a, p, err := s.Attachment(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, data) || a.Size != int64(len(data)) {
			t.Fatalf("attachment %s = %+v at %s: %q, %v", ref, a, p, got, err)
		}
	}
	for ref, want := range map[string]error{"9": bus.ErrNotFound, "nope": bus.ErrInvalid, "0": bus.ErrInvalid} {
		if _, _, err := s.Attachment(ctx, ref); !errors.Is(err, want) {
			t.Fatalf("attachment %q: %v, want %v", ref, err, want)
		}
	}
}

func TestOversizedAttachmentWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	s := open(t, path)
	ctx := context.Background()
	_, err := s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "big",
		Attachments: []bus.AttachmentInput{{Name: "ok.txt", Data: []byte("ok")}, {Name: "big.bin", Data: make([]byte, bus.MaxAttachmentSize+1)}}})
	if !errors.Is(err, bus.ErrTooLarge) {
		t.Fatalf("post: %v, want ErrTooLarge", err)
	}
	for _, table := range []string{"messages", "attachments", "channels"} {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s rows = %d, %v", table, n, err)
		}
	}
	if _, err := os.Stat(path + ".files"); !os.IsNotExist(err) {
		t.Fatalf("files dir after refused post: %v", err)
	}
}

func TestOldStoreMigratesToAttachments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	const before = 3 // the schema before attachments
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
	for _, q := range []string{
		`INSERT INTO actors VALUES ('ana', '', 'x', 'x')`,
		`INSERT INTO channels VALUES ('c', 0, 'ana', 'x')`,
		`INSERT INTO messages(channel, author, text, idempotency_key, payload_hash, created_at)
VALUES ('c', 'ana', 'old', 'k', x'00', '2026-01-01T00:00:00.000000000Z')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s := open(t, path)
	if v, err := s.SchemaVersion(ctx); err != nil || v != len(migrations) || v <= before {
		t.Fatalf("version = %d, %v", v, err)
	}
	got, err := s.Read(ctx, bus.ReadFilter{})
	if err != nil || len(got) != 1 || got[0].Text != "old" || got[0].Attachments != nil {
		t.Fatalf("old messages = %+v, %v", got, err)
	}
	p, err := s.Post(ctx, bus.PostInput{Re: got[0].ID, Author: "ana", Text: "new",
		Attachments: []bus.AttachmentInput{{Name: "n.txt", Data: []byte("n")}}})
	if err != nil || len(p.Message.Attachments) != 1 {
		t.Fatalf("post after migration = %+v, %v", p, err)
	}
}
