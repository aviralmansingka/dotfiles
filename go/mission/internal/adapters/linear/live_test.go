package linear

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/tracker"
)

func TestLinearLive(t *testing.T) {
	if os.Getenv("MISSION_LINEAR_LIVE") != "1" {
		t.Skip("set MISSION_LINEAR_LIVE=1 to create and close a scratch issue")
	}
	team := strings.TrimSpace(os.Getenv("MISSION_LINEAR_SCRATCH_TEAM"))
	if team == "" {
		t.Fatal("set MISSION_LINEAR_SCRATCH_TEAM to a scratch team key or UUID")
	}
	client := &Tracker{Team: team}
	id := strings.ToLower(rand.Text())
	r := tracker.Record{Handle: "scratch/live-" + id, Title: "Mission live test " + id, State: "ready"}
	ticket, err := client.Sync(r, tracker.Event{ID: id + "-define", Kind: "define"})
	if err != nil || ticket == nil || ticket.ID == "" {
		t.Fatalf("define: ticket=%+v err=%v", ticket, err)
	}
	r.Ticket, r.State = ticket, "succeeded"
	closed, err := client.Sync(r, tracker.Event{ID: id + "-succeeded", Kind: "succeeded"})
	if err != nil || closed == nil || closed.ID != ticket.ID {
		t.Fatalf("close: ticket=%+v err=%v", closed, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	a := api{ctx: ctx, endpoint: endpoint, key: strings.TrimSpace(os.Getenv("LINEAR_API_KEY"))}
	var data struct {
		Issue struct{ State struct{ Name string } }
	}
	if err := a.query(`query Verify($id: String!) { issue(id: $id) { state { name } } }`, fields{"id": ticket.ID}, &data); err != nil || data.Issue.State.Name != "Done" {
		t.Fatalf("read back: state=%q err=%v", data.Issue.State.Name, err)
	}
}
