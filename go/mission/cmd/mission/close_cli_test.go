package main

import (
	"testing"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/sortie"
)

func TestCloseIsIdempotent(t *testing.T) {
	s, h := fixture(t)
	first, e := s.sorties().Close(h, "retired", true)
	must(t, e)
	second, e := cli(t, s, "cancel", h, "--note", "again")
	if e != nil {
		t.Fatal(e)
	}
	v, ok := second.(sortie.ClosedView)
	if !ok || !v.Already || v.Status != ledger.ClosedStatus || v.Handle != h {
		t.Fatalf("second close is not idempotent: %+v", second)
	}
	if v.ClosedAt != first.ClosedAt || v.CloseNote != "retired" {
		t.Fatalf("second close overwrote the record: %+v", v)
	}
}
