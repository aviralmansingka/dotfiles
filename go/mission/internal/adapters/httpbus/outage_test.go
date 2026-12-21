package httpbus

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func TestAWaitRidesOutARestartingServer(t *testing.T) {
	s := sqlite(t, filepath.Join(t.TempDir(), "bus.db"))
	h := &Handler{Backend: s, Tokens: map[string]string{Admin: "admin-token"}}
	var waits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/call/wait" && waits.Add(1) <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	c := client(t, ts.URL, "admin-token")
	m, err := c.Post(context.Background(), bus.PostInput{Channel: "c", Author: "ana", Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := c.Wait(context.Background(), 0); err != nil || id != m.Message.ID || waits.Load() != 3 {
		t.Fatalf("wait = %d, %v after %d tries", id, err, waits.Load())
	}
}

func TestAWaitGivesUpOnAServerThatStaysDown(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	t.Cleanup(ts.Close)
	c := client(t, ts.URL, "admin-token")
	c.Ride = 400 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Wait(ctx, 0); err == nil || ctx.Err() != nil {
		t.Fatalf("wait = %v", err)
	}
}

func TestAPostWaitsForAServerThatIsStartingAndLandsOnce(t *testing.T) {
	s := sqlite(t, filepath.Join(t.TempDir(), "bus.db"))
	hold, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := hold.Addr().String()
	hold.Close()
	srv := &http.Server{Handler: &Handler{Backend: s, Tokens: map[string]string{Admin: "admin-token"}}}
	t.Cleanup(func() { srv.Close() })
	go func() {
		time.Sleep(500 * time.Millisecond)
		if ln, err := net.Listen("tcp", addr); err == nil {
			srv.Serve(ln)
		}
	}()
	c := client(t, "http://"+addr, "admin-token")
	if _, err := c.Post(context.Background(), bus.PostInput{Channel: "c", Author: "ana", Text: "early"}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Read(context.Background(), bus.ReadFilter{Channel: "c"}); err != nil || len(got) != 1 {
		t.Fatalf("%d messages, %v", len(got), err)
	}
}
