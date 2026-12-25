package httpbus

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

func bucketBus(t *testing.T) (*pgbus.Store, string) {
	t.Helper()
	bucket := blobstore.ScratchBucket(t)
	dsn := pgbus.ScratchURL(t)
	s, err := pgbus.Open(context.Background(), dsn, blobstore.Dir(t.TempDir()), bucket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dsn
}

func TestPortConformanceOverPostgresWithABucket(t *testing.T) {
	bustest.Run(t, func(t *testing.T) (bus.Store, func(*testing.T) bus.Store) {
		s, _ := bucketBus(t)
		base := serve(t, s, nil)
		return client(t, base, "admin-token"), func(t *testing.T) bus.Store { return client(t, base, "admin-token") }
	})
}

func TestPortConformanceOverSQLiteWithABucket(t *testing.T) {
	bustest.Run(t, func(t *testing.T) (bus.Store, func(*testing.T) bus.Store) {
		bucket := blobstore.ScratchBucket(t)
		path := filepath.Join(t.TempDir(), "bus.db")
		s, err := sqlitebus.Open(context.Background(), path, blobstore.Dir(path+".files"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		s.UseBucket(bucket)
		base := serve(t, s, nil)
		return client(t, base, "admin-token"), func(t *testing.T) bus.Store { return client(t, base, "admin-token") }
	})
}

func TestAttachmentBytesGoStraightToTheBucket(t *testing.T) {
	s, dsn := bucketBus(t)
	var through []string
	h := &Handler{Backend: s, Tokens: map[string]string{Admin: "admin-token"}}
	srv := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/blobs/") {
			through = append(through, r.Method+" "+r.URL.Path)
		}
		h.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	ctx := context.Background()
	poster, reader := client(t, ts.URL, "admin-token"), client(t, ts.URL, "admin-token")
	data := []byte("boot ok\n")
	posted, err := poster.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "log",
		Attachments: []bus.AttachmentInput{{Name: "boot.log", Data: data}}})
	if err != nil {
		t.Fatal(err)
	}
	a := posted.Message.Attachments[0]
	if a.Size != int64(len(data)) || a.ContentType == "" || a.SHA256 != blob.Sum(data) {
		t.Fatalf("attachment = %+v", a)
	}
	_, path, err := reader.Attachment(ctx, a.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(data) || filepath.Dir(path) != string(reader.Cache.(blobstore.Dir)) {
		t.Fatalf("%s holds %q", path, got)
	}
	if len(through) != 0 {
		t.Fatalf("bytes passed through the server: %v", through)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var inDB sql.NullString
	if err := db.QueryRow(`SELECT data FROM blobs WHERE sha256 = $1`, a.SHA256).Scan(&inDB); err != nil || inDB.Valid {
		t.Fatalf("blobs row = %v, %v", inDB, err)
	}
	if _, err := poster.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	missing := postArgs{In: bus.PostInput{Channel: "c", Author: "ana", Text: "ghost"},
		Files: []fileRef{{Name: "ghost.txt", SHA256: blob.Sum([]byte("never uploaded"))}}}
	if err := poster.call(ctx, "post", missing, nil); err == nil || !strings.Contains(err.Error(), "upload ghost.txt") {
		t.Fatalf("a post of a blob that is not in the bucket: %v", err)
	}
}
