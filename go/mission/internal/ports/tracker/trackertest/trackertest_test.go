package trackertest

import (
	"errors"
	"reflect"
	"testing"

	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
)

func vault(t *testing.T) *vaultfs.Store {
	t.Helper()
	s, err := vaultfs.Open(t.TempDir(), vaultfs.WithLockDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRepo(sample().Repo, t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVaultConformance(t *testing.T) {
	s := vault(t)
	Run(t, s, s.Create)
}

func TestFakeConformance(t *testing.T) {
	var f Fake
	Run(t, &f, f.Create)
}

func TestVaultSyncIsNoOp(t *testing.T) {
	s := vault(t)
	r, err := s.Create(sample())
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Read(r.Handle)
	if err != nil {
		t.Fatal(err)
	}
	projected := tracker.Project(before)
	projected.Title = "Changed"
	projected.State = "running"
	if ticket, err := s.Sync(projected, tracker.Event{Kind: "start"}); err != nil || ticket != nil {
		t.Fatalf("Sync = %+v, %v", ticket, err)
	}
	after, err := s.Read(r.Handle)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("Read after Sync = %+v, %v, want %+v", after, err, before)
	}
}

func TestFakeRecordsSyncsIncludingFailures(t *testing.T) {
	var f Fake
	r := tracker.Record{Handle: "dotfiles/tracker-test"}
	first := tracker.Event{Kind: "define"}
	if ticket, err := f.Sync(r, first); err != nil || ticket != nil {
		t.Fatalf("Sync = %+v, %v", ticket, err)
	}
	second := tracker.Event{Kind: "start", Step: "S01"}
	failure := errors.New("offline")
	f.OnSync = func(record tracker.Record, event tracker.Event) (*mission.Ticket, error) {
		if !reflect.DeepEqual(record, r) || !reflect.DeepEqual(event, second) {
			t.Fatalf("OnSync(%+v, %+v)", record, event)
		}
		return nil, failure
	}
	if _, err := f.Sync(r, second); !errors.Is(err, failure) {
		t.Fatalf("Sync error = %v, want %v", err, failure)
	}
	want := []Call{{Record: r, Event: first}, {Record: r, Event: second}}
	if !reflect.DeepEqual(f.Calls, want) {
		t.Fatalf("calls = %+v, want %+v", f.Calls, want)
	}
}
