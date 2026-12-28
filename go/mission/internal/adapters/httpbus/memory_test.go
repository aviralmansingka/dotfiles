package httpbus

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

func TestMemoryOverHTTP(t *testing.T) {
	c := client(t, serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), nil), "admin-token")
	bustest.RunMemory(t, c, c)
}

func TestATokenOnlyReachesItsOwnNotes(t *testing.T) {
	base := serve(t, sqlite(t, filepath.Join(t.TempDir(), "bus.db")), &Handler{Tokens: map[string]string{"ana": "ana-token", "ana/captain-docs": "crew-token", "bo": "bo-token"}})
	ana, crew, bo, ctx := client(t, base, "ana-token"), client(t, base, "crew-token"), client(t, base, "bo-token"), context.Background()
	n, err := ana.Remember(ctx, bus.NoteInput{Actor: "ana", Kind: bus.NoteRule, Text: "Always squash."})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := crew.Notes(ctx, bus.NoteFilter{Owner: "ana"}); err != nil || len(got) != 1 {
		t.Fatalf("the crew reads %+v, %v", got, err)
	}
	for name, do := range map[string]func() error{
		"bo lists": func() error { _, err := bo.Notes(ctx, bus.NoteFilter{Owner: "ana"}); return err },
		"bo adds": func() error {
			_, err := bo.Remember(ctx, bus.NoteInput{Actor: "ana", Kind: bus.NoteRule, Text: "x"})
			return err
		},
		"bo removes": func() error { _, err := bo.Forget(ctx, bus.ForgetInput{Actor: "ana", ID: n.ID}); return err },
		"captain adds": func() error {
			_, err := crew.Remember(ctx, bus.NoteInput{Actor: "ana", Kind: bus.NoteRule, Text: "x"})
			return err
		},
		"captain as it": func() error {
			_, err := crew.Forget(ctx, bus.ForgetInput{Actor: "ana/captain-docs", ID: n.ID})
			return err
		},
	} {
		if err := do(); !errors.Is(err, bus.ErrForbidden) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
