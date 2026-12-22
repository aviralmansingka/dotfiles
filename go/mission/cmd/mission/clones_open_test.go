package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/usage"
	"mission.local/prototype/internal/ports/usage/usagetest"
	"mission.local/prototype/internal/ui/holotable"
)

func (d *openDesk) writeTranscript(t *testing.T) {
	t.Helper()
	file := transcriptFile("claude", d.worktree, "sess-1")
	must(t, os.MkdirAll(filepath.Dir(file), 0o755))
	must(t, os.WriteFile(file, []byte(`{"type":"user","sessionId":"sess-1","timestamp":"2026-12-21T10:00:00Z","message":{"role":"user","content":"S01"}}
{"type":"assistant","sessionId":"sess-1","timestamp":"2026-12-21T10:05:00Z","message":{"id":"m1","model":"claude-x","usage":{"input_tokens":1,"output_tokens":2,"cache_read_input_tokens":3,"cache_creation_input_tokens":4}}}
`), 0o600))
}

func (d *openDesk) syncedLaneActor(t *testing.T) string {
	t.Helper()
	d.writeTranscript(t)
	records, err := d.s.ledger().List()
	must(t, err)
	store := usagetest.NewFake()
	synced, err := collector(store).SyncAttempts(context.Background(), records, transcriptFile)
	must(t, err)
	turns, err := store.Usage(context.Background(), usage.Filter{})
	must(t, err)
	if synced.Attempts != 1 || len(turns) != 1 {
		t.Fatalf("the trooper's attempt syncs one turn: %+v %+v", synced, turns)
	}
	return turns[0].Actor
}

func TestClonesOOnALiveLaneMaximizesItsPaneInRex(t *testing.T) {
	d := newOpenDesk(t)
	actor := d.syncedLaneActor(t)
	r, err := d.holotable(true).Open(holotable.AgentTarget{Author: actor}, "aviral")
	must(t, err)
	if r.Flash != openTrooper+": maximized" || r.Copy != "" || len(d.rex.args("session.zoom_block")) == 0 {
		t.Fatalf("the live lane's pane is maximized: %+v %v", r, d.rex.log)
	}
}

func TestClonesOOnAnEndedLaneRevivesItsSession(t *testing.T) {
	d := newOpenDesk(t)
	actor := d.syncedLaneActor(t)
	d.finish(t)
	r, err := d.holotable(true).Open(holotable.AgentTarget{Author: actor}, "aviral")
	must(t, err)
	if r.Flash != openTrooper+": revived" || len(d.rex.args("session.new_layer")) == 0 {
		t.Fatalf("the ended lane's session is revived in a float: %+v %v", r, d.rex.log)
	}
}

func TestCrewUsageIsRecordedWithNoCommand(t *testing.T) {
	d := newOpenDesk(t)
	d.writeTranscript(t)
	store := usagetest.NewFake()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		followUsage(ctx, d.s, store, func(e error) { t.Error(e) })
	}()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		turns, err := store.Usage(ctx, usage.Filter{})
		must(t, err)
		if len(turns) == 1 && turns[0].Mission != "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("turns %+v", turns)
		}
	}
}
