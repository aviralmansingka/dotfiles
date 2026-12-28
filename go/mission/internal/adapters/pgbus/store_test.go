package pgbus

import (
	"context"
	"os"
	"testing"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

func open(t *testing.T, dsn string) *Store {
	t.Helper()
	s, err := Open(context.Background(), dsn, blobstore.Dir(t.TempDir()), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestTwoDispatchersNeverTakeOneJob(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunDispatchRace(t, s, s, s)
}

func TestDispatchScope(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunDispatchScope(t, s, s)
}

func TestCommanderConversation(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunCommanderConversation(t, s, s)
}

func TestThreadReplies(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunThreadReplies(t, s, s)
}

func TestCommanderReport(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunCommanderReport(t, s, s)
}

func TestMissionAddressee(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunMissionAddressee(t, s, s)
}

func TestLiveCaptain(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunLiveCaptain(t, s, s)
}

func TestPortConformance(t *testing.T) {
	bustest.Run(t, func(t *testing.T) (bus.Store, func(*testing.T) bus.Store) {
		dsn := ScratchURL(t)
		return open(t, dsn), func(t *testing.T) bus.Store { return open(t, dsn) }
	})
}

func TestMigrationsAreIdempotent(t *testing.T) {
	dsn := ScratchURL(t)
	s := open(t, dsn)
	again := open(t, dsn)
	for _, st := range []*Store{s, again} {
		if v, err := st.SchemaVersion(context.Background()); err != nil || v != len(migrations) {
			t.Fatalf("version = %d, %v", v, err)
		}
	}
}

func TestAttachmentBytesRoundTripThroughTheDatabase(t *testing.T) {
	dsn := ScratchURL(t)
	s := open(t, dsn)
	ctx := context.Background()
	data := []byte("boot ok\n")
	m, err := s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "log", Attachments: []bus.AttachmentInput{{Name: "boot.log", Data: data}}})
	if err != nil {
		t.Fatal(err)
	}
	other := open(t, dsn)
	a, path, err := other.Attachment(ctx, m.Message.Attachments[0].SHA256)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(data) || a.Name != "boot.log" {
		t.Fatalf("attachment %+v at %s = %q, %v", a, path, got, err)
	}
	if err := s.Put(ctx, blob.Sum(data), []byte("tampered")); err == nil {
		t.Fatal("a blob whose bytes do not match its hash was stored")
	}
}

func TestRebindNumbersPlaceholders(t *testing.T) {
	if got := rebind(`SELECT ? WHERE a = ? AND b IN (?,?)`); got != `SELECT $1 WHERE a = $2 AND b IN ($3,$4)` {
		t.Fatal(got)
	}
}
