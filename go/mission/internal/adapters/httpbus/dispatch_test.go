package httpbus

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

func TestDispatchScopeOverHTTP(t *testing.T) {
	c := client(t, serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil), "admin-token")
	bustest.RunDispatchScope(t, c, c)
}

func TestCommanderConversationOverHTTP(t *testing.T) {
	c := client(t, serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil), "admin-token")
	bustest.RunCommanderConversation(t, c, c)
}

func TestThreadRepliesOverHTTP(t *testing.T) {
	c := client(t, serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil), "admin-token")
	bustest.RunThreadReplies(t, c, c)
}

func TestCommanderReportOverHTTP(t *testing.T) {
	c := client(t, serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil), "admin-token")
	bustest.RunCommanderReport(t, c, c)
}

func TestMissionAddresseeOverHTTP(t *testing.T) {
	c := client(t, serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil), "admin-token")
	bustest.RunMissionAddressee(t, c, c)
}

func TestLiveCaptainOverHTTP(t *testing.T) {
	c := client(t, serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil), "admin-token")
	bustest.RunLiveCaptain(t, c, c)
}

func TestReportsOverHTTP(t *testing.T) {
	lab := sqlite(t, filepath.Join(t.TempDir(), "bus.db"))
	c := client(t, serve(t, lab, nil), "admin-token")
	bustest.RunReports(t, c, c, c, lab)
}

func TestDelegationOverHTTP(t *testing.T) {
	lab := sqlite(t, filepath.Join(t.TempDir(), "bus.db"))
	remote := client(t, serve(t, lab, nil), "admin-token")
	bustest.RunDelegation(t, remote, lab, remote)
}

func TestATokenOnlyBlocksItsOwnDelegations(t *testing.T) {
	base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), &Handler{Tokens: map[string]string{"ana": "ana-token", "bo": "bo-token"}})
	ana, bo := client(t, base, "ana-token"), client(t, base, "bo-token")
	ctx := context.Background()
	for _, a := range []string{"ana/commander", "ana/captain-spinner"} {
		if err := ana.RegisterActor(ctx, a, ""); err != nil {
			t.Fatal(err)
		}
	}
	source, err := ana.Post(ctx, bus.PostInput{Channel: bus.CommanderChannel, Author: "ana", Text: "Fix the spinner."})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := ana.Delegate(ctx, bus.DelegateInput{Sender: "ana/commander", Recipient: "ana/captain-spinner", Source: source.Message.ID, Channel: "m/dotfiles/spinner", Mission: "dotfiles/spinner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := bo.BlockDelegation(ctx, sent[0].Delivery.ID, "host", "gone"); !errors.Is(err, bus.ErrForbidden) {
		t.Fatalf("bo blocking ana's delegation: %v, want ErrForbidden", err)
	}
	if _, dup, err := ana.BlockDelegation(ctx, sent[0].Delivery.ID, "host", "gone"); err != nil || dup {
		t.Fatalf("ana blocking their own delegation: duplicate=%v, %v", dup, err)
	}
}

func TestTheLabAndARemoteDispatcherNeverTakeOneJob(t *testing.T) {
	lab := sqlite(t, filepath.Join(t.TempDir(), "bus.db"))
	remote := client(t, serve(t, lab, nil), "admin-token")
	bustest.RunDispatchRace(t, lab, lab, remote)
}

func TestATokenOnlyDispatchesItsOwnAgents(t *testing.T) {
	lab := sqlite(t, filepath.Join(t.TempDir(), "bus.db"))
	base := serve(t, lab, &Handler{Tokens: map[string]string{"ana": "ana-token", "bo": "bo-token"}})
	ana, bo := client(t, base, "ana-token"), client(t, base, "bo-token")
	ctx := context.Background()
	if err := ana.RegisterActor(ctx, "ana/commander", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := bo.DispatchFloor(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := ana.Post(ctx, bus.PostInput{Channel: "general", Author: "ana", Text: "@commander hi", Mentions: []string{"ana/commander"}}); err != nil {
		t.Fatal(err)
	}
	if n, err := bo.QueueDispatch(ctx, 0); err != nil || n != 1 {
		t.Fatalf("queued %d, %v", n, err)
	}
	if open, err := bo.OpenDispatch(ctx); err != nil || len(open) != 0 {
		t.Fatalf("bo sees ana's jobs: %+v, %v", open, err)
	}
	open, err := ana.OpenDispatch(ctx)
	if err != nil || len(open) != 1 || !open[0].Ready {
		t.Fatalf("ana's jobs = %+v, %v", open, err)
	}
	id := open[0].ID
	for name, do := range map[string]func() error{
		"take":    func() error { _, err := bo.TakeDispatch(ctx, id, time.Hour); return err },
		"end":     func() error { return bo.EndDispatch(ctx, id, "done", "") },
		"retry":   func() error { return bo.RetryDispatch(ctx, id, time.Now(), "") },
		"renew":   func() error { return bo.RenewDispatch(ctx, id, time.Hour) },
		"session": func() error { return bo.SetDispatchSession(ctx, bus.DispatchSession{Actor: "ana/commander"}) },
	} {
		if err := do(); !errors.Is(err, bus.ErrForbidden) {
			t.Fatalf("bo's %s of ana's job: %v, want ErrForbidden", name, err)
		}
	}
	if taken, err := ana.TakeDispatch(ctx, id, time.Hour); err != nil || !taken {
		t.Fatalf("ana's take = %v, %v", taken, err)
	}
	for range 2 {
		if err := ana.EndDispatch(ctx, id, "done", "replied"); err != nil {
			t.Fatalf("ending twice after a lost answer: %v", err)
		}
	}
}
