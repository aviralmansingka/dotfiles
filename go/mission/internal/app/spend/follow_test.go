package spend

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/usage"
	"mission.local/prototype/internal/ports/usage/usagetest"
)

func parseCount(h string, r io.Reader) ([]usage.Turn, error) {
	var n int
	if err := json.NewDecoder(r).Decode(&n); err != nil {
		return nil, err
	}
	at := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	var out []usage.Turn
	for i := range n {
		out = append(out, usage.Turn{Key: usage.Key(h, "s1", i), Harness: h, Session: "s1", Seq: i, Started: at, Ended: at.Add(time.Minute), Output: 1})
	}
	return out, nil
}

func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func crewRecord(file string, status mission.AttemptStatus) []Source {
	return CrewSources([]mission.Record{{Handle: "dotfiles/demo", State: mission.State{Attempts: []mission.Attempt{
		{ID: "A0", Agent: "trooper-bad-01", Harness: "pi", SessionFile: filepath.Join(filepath.Dir(file), "bad"), Status: mission.AttemptSucceeded},
		{ID: "A1", Agent: "trooper-demo-01", Step: "S01", Harness: "pi", SessionID: "s1", SessionFile: file, Status: status},
	}}}}, "ana", func(_, _, session string) string { return session })
}

func TestAPassReadsOnlyWhatChanged(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s1")
	write(t, file, "1")
	write(t, filepath.Join(dir, "bad"), "?")
	store := usagetest.NewFake()
	c, seen := Collector{Store: store, Parse: parseCount}, map[string]reading{}
	pass := func(status mission.AttemptStatus) Synced {
		t.Helper()
		got, err := c.sync(t.Context(), crewRecord(file, status), seen)
		if err == nil {
			t.Fatal("the unreadable transcript is reported")
		}
		return got
	}
	if got := pass(mission.AttemptRunning); got.Sessions != 1 || got.Turns != 1 {
		t.Fatalf("one bad transcript stopped the rest: %+v", got)
	}
	if got := pass(mission.AttemptRunning); got.Sessions != 0 {
		t.Fatalf("an unchanged transcript was read again: %+v", got)
	}
	write(t, file, "2 ")
	if got := pass(mission.AttemptRunning); got.Turns != 2 {
		t.Fatalf("a grown transcript was not read: %+v", got)
	}
	pass(mission.AttemptSucceeded)
	turns, _ := store.Usage(t.Context(), usage.Filter{})
	if len(turns) != 2 || turns[1].Open {
		t.Fatalf("the ended attempt's last turn stays open: %+v", turns)
	}
}

func TestADispatchedTurnKeepsItsMission(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s1")
	write(t, file, "1")
	store := usagetest.NewFake()
	c := Collector{Store: store, Parse: parseCount}
	if _, err := c.Sync(t.Context(), crewRecord(file, mission.AttemptSucceeded)); err != nil {
		t.Fatal(err)
	}
	write(t, file, "2")
	if _, err := c.Collect(t.Context(), Source{Actor: "ana/trooper-demo-01", Harness: "pi", Session: "s1", Thread: 7, File: file}); err != nil {
		t.Fatal(err)
	}
	turns, _ := store.Usage(t.Context(), usage.Filter{Mission: "dotfiles/demo"})
	if len(turns) != 2 || turns[1].Step != "S01" || turns[1].Thread != 0 {
		t.Fatalf("turns %+v", turns)
	}
}

func TestFollowRecordsNewTurnsAndReportsAnErrorOnce(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s1")
	write(t, file, "1")
	store := usagetest.NewFake()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls, reports := 0, 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		Collector{Store: store, Parse: parseCount}.Follow(ctx, func() ([]Source, error) {
			calls++
			if calls <= 3 {
				return nil, errors.New("bus is down")
			}
			if calls == 6 {
				cancel()
			}
			return crewRecord(file, mission.AttemptRunning), nil
		}, time.Millisecond, func(error) { reports++ })
	}()
	<-done
	turns, _ := store.Usage(t.Context(), usage.Filter{})
	if len(turns) != 1 || !turns[0].Open || reports != 1 {
		t.Fatalf("turns %+v, %d reports", turns, reports)
	}
}
