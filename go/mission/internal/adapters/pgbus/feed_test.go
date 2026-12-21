package pgbus

import (
	"context"
	"io"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

type link struct {
	mu    sync.Mutex
	up    bool
	conns []net.Conn
}

func (l *link) set(up bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.up = up
	if !up {
		for _, c := range l.conns {
			c.Close()
		}
		l.conns = nil
	}
}

func (l *link) join(client net.Conn, host string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	server, err := net.Dial("tcp", host)
	if err != nil || !l.up {
		client.Close()
		return
	}
	l.conns = append(l.conns, client, server)
	go func() { io.Copy(server, client); server.Close() }()
	go func() { io.Copy(client, server); client.Close() }()
}

func cuttable(t *testing.T, dsn string) (string, *link) {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l, host := &link{up: true}, u.Host
	t.Cleanup(func() { ln.Close(); l.set(false) })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go l.join(c, host)
		}
	}()
	u.Host = ln.Addr().String()
	return u.String(), l
}

func TestAWaitOutlivesADatabaseOutage(t *testing.T) {
	dsn := ScratchURL(t)
	through, wire := cuttable(t, dsn)
	s, other := open(t, through), open(t, dsn)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	type woke struct {
		id  int64
		err error
	}
	done := make(chan woke, 20)
	for range cap(done) {
		go func() {
			id, err := s.Wait(ctx, 0)
			done <- woke{id, err}
		}()
	}
	time.Sleep(300 * time.Millisecond)
	wire.set(false)
	m, err := other.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "during the outage"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	wire.set(true)
	for range cap(done) {
		if w := <-done; w.err != nil || w.id != m.Message.ID {
			t.Fatalf("woke with #%d, %v", w.id, w.err)
		}
	}
	s.feed.mu.Lock()
	defer s.feed.mu.Unlock()
	if s.feed.waiters != 0 {
		t.Fatalf("%d waiters left", s.feed.waiters)
	}
}

func TestAWaitReportsAnOutageThatDoesNotEnd(t *testing.T) {
	through, wire := cuttable(t, ScratchURL(t))
	s := open(t, through)
	s.outage = 300 * time.Millisecond
	wire.set(false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := s.Wait(ctx, 0); err == nil || ctx.Err() != nil {
		t.Fatalf("wait = %v", err)
	}
}
