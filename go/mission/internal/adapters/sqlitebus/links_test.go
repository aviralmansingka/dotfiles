package sqlitebus

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestLinksBindOneKeyToOneMessagePerSystem(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	a, err := s.Post(ctx, bus.PostInput{Channel: "general", Author: "aviral", Text: "a"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Post(ctx, bus.PostInput{Channel: "general", Author: "aviral", Text: "b"})
	if err != nil {
		t.Fatal(err)
	}
	link := bus.Link{System: "github", Key: "acme/app#1", Message: a.Message.ID, Origin: bus.LinkOriginRemote}
	for range 2 {
		if err := s.PutLink(ctx, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutLink(ctx, bus.Link{System: "linear", Key: "acme/app#1", Message: a.Message.ID, Origin: bus.LinkOriginBus}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []bus.Link{
		{System: "github", Key: "acme/app#1", Message: b.Message.ID, Origin: bus.LinkOriginRemote},
		{System: "github", Key: "acme/app#2", Message: a.Message.ID, Origin: bus.LinkOriginRemote},
		{System: "github", Key: "acme/app#1", Message: a.Message.ID, Origin: bus.LinkOriginBus},
		{System: "github", Key: "x", Message: 999, Origin: bus.LinkOriginRemote},
		{System: "", Key: "x", Message: a.Message.ID, Origin: bus.LinkOriginRemote},
	} {
		if err := s.PutLink(ctx, bad); err == nil {
			t.Fatalf("%+v linked", bad)
		}
	}
	if got, err := s.LinkByKey(ctx, "github", "acme/app#1"); err != nil || got != link {
		t.Fatalf("by key %+v, %v", got, err)
	}
	if got, err := s.LinkByMessage(ctx, "github", a.Message.ID); err != nil || got != link {
		t.Fatalf("by message %+v, %v", got, err)
	}
	if _, err := s.LinkByMessage(ctx, "github", b.Message.ID); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("unlinked message: %v", err)
	}
}

func TestSyncCursorsAreKeyedBySystemAndName(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bus.db")
	s := open(t, path)
	if _, err := s.SyncCursor(ctx, "github", "since:acme/app"); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("fresh cursor: %v", err)
	}
	for _, v := range []string{"2026-12-01T00:00:00Z", "2026-12-02T00:00:00Z"} {
		if err := s.SetSyncCursor(ctx, "github", "since:acme/app", v); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetSyncCursor(ctx, "linear", "since:acme/app", "other"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open(t, path)
	if got, err := s.SyncCursor(ctx, "github", "since:acme/app"); err != nil || got != "2026-12-02T00:00:00Z" {
		t.Fatalf("cursor %q, %v", got, err)
	}
}
