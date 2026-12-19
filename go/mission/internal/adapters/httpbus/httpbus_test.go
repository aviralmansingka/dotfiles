package httpbus

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

func serve(t *testing.T, b Backend, h *Handler) string {
	t.Helper()
	if h == nil {
		h = &Handler{}
	}
	h.Backend = b
	if h.Tokens == nil {
		h.Tokens = map[string]string{Admin: "admin-token"}
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func client(t *testing.T, base, token string) *Client {
	return &Client{Base: base, Token: token, HTTP: &http.Client{}, Cache: blobstore.Dir(t.TempDir())}
}

func sqlite(t *testing.T, path string) *sqlitebus.Store {
	t.Helper()
	s, err := sqlitebus.Open(context.Background(), path, blobstore.Dir(path+".files"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPortConformanceOverSQLite(t *testing.T) {
	bustest.Run(t, func(t *testing.T) (bus.Store, func(*testing.T) bus.Store) {
		base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil)
		return client(t, base, "admin-token"), func(t *testing.T) bus.Store { return client(t, base, "admin-token") }
	})
}

func TestPortConformanceOverPostgres(t *testing.T) {
	bustest.Run(t, func(t *testing.T) (bus.Store, func(*testing.T) bus.Store) {
		s, err := pgbus.Open(context.Background(), pgbus.ScratchURL(t), blobstore.Dir(t.TempDir()), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		base := serve(t, s, nil)
		return client(t, base, "admin-token"), func(t *testing.T) bus.Store { return client(t, base, "admin-token") }
	})
}

func TestTokensScopeActors(t *testing.T) {
	base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), &Handler{Tokens: map[string]string{
		Admin: "admin-token", "ana": "ana-token", "bo/captain": "bo-captain-token"}})
	ctx := context.Background()
	ana, captain := client(t, base, "ana-token"), client(t, base, "bo-captain-token")
	for _, actor := range []string{"ana", "ana/scout"} {
		if _, err := ana.Post(ctx, bus.PostInput{Channel: "c", Author: actor, Text: "hi"}); err != nil {
			t.Fatalf("ana as %s: %v", actor, err)
		}
	}
	for _, c := range []struct {
		cl    *Client
		actor string
	}{{ana, "bo"}, {ana, "anabel"}, {captain, "bo"}, {captain, "bo/scout"}} {
		if _, err := c.cl.Post(ctx, bus.PostInput{Channel: "c", Author: c.actor, Text: "hi"}); !errors.Is(err, bus.ErrForbidden) {
			t.Fatalf("post as %s: %v, want ErrForbidden", c.actor, err)
		}
	}
	if err := ana.SetSlackCursor(ctx, 3); !errors.Is(err, bus.ErrForbidden) {
		t.Fatalf("a user moved the Slack cursor: %v", err)
	}
	if _, err := client(t, base, "wrong").Head(ctx); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("a wrong token: %v, want ErrUnauthorized", err)
	}
	if err := client(t, base, "wrong").Health(ctx); err != nil {
		t.Fatalf("health needs no token: %v", err)
	}
	for cl, want := range map[*Client]string{ana: "ana", captain: "bo/captain", client(t, base, "admin-token"): Admin} {
		if got, err := cl.Whoami(ctx); err != nil || got != want {
			t.Fatalf("whoami = %q, %v; want %q", got, err, want)
		}
	}
	if u, err := ana.PresignedURL(ctx, http.MethodGet, blob.Sum(nil)); err != nil || u != "" {
		t.Fatalf("a bus without a bucket presigned %q, %v", u, err)
	}
	if _, err := ana.Read(ctx, bus.ReadFilter{Channel: "c"}); err != nil {
		t.Fatal(err)
	}
}

func TestLongPollIsBoundedAndRepolled(t *testing.T) {
	s := sqlite(t, filepath.Join(t.TempDir(), "bus.db"))
	polls := 0
	h := &Handler{MaxWait: 50 * time.Millisecond}
	base := serve(t, s, h)
	counting := client(t, base, "admin-token")
	counting.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/call/wait" {
			polls++
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	ctx := context.Background()
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "late"})
	}()
	wctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	head, err := counting.Wait(wctx, 0)
	if err != nil || head != 1 {
		t.Fatalf("wait = %d, %v", head, err)
	}
	if polls < 3 {
		t.Fatalf("one wait made %d polls; the server should cut each at MaxWait", polls)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAttachmentsDownloadOnceIntoTheCache(t *testing.T) {
	base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil)
	ctx := context.Background()
	poster, reader := client(t, base, "admin-token"), client(t, base, "admin-token")
	posted, err := poster.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "log",
		Attachments: []bus.AttachmentInput{{Name: "run.log", Data: []byte("ok\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	a, path, err := reader.Attachment(ctx, "1")
	if err != nil || a.SHA256 != posted.Message.Attachments[0].SHA256 {
		t.Fatalf("attachment %+v, %v", a, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "ok\n" || filepath.Dir(path) != string(reader.Cache.(blobstore.Dir)) {
		t.Fatalf("%s holds %q", path, got)
	}
	if _, err := reader.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := reader.putBlob(ctx, blob.Sum([]byte("a")), []byte("b")); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("mismatched upload: %v", err)
	}
}

func TestWakeFollowsWrites(t *testing.T) {
	var woke []string
	base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), &Handler{Wake: func(a string) { woke = append(woke, a) }})
	c := client(t, base, "admin-token")
	ctx := context.Background()
	m, _ := c.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "hi", IdempotencyKey: "k"})
	c.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "hi", IdempotencyKey: "k"})
	c.React(ctx, "bo/captain", m.Message.ID, "eyes", false)
	c.Typing(ctx, "ana", "c", 0)
	if len(woke) != 3 || woke[0] != "ana" || woke[1] != "" || woke[2] != "ana" {
		t.Fatalf("woke = %q", woke)
	}
}

func TestIsURL(t *testing.T) {
	for s, want := range map[string]bool{
		"https://bus.example.com": true, "http://127.0.0.1:8787": true, "http://localhost:1": true,
		"http://bus.example.com": false, "/tmp/bus.db": false, "postgres://x": false,
	} {
		if IsURL(s) != want {
			t.Errorf("IsURL(%q) = %v", s, !want)
		}
	}
}
