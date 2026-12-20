package main

import (
	"testing"

	"mission.local/prototype/internal/app/missions"
)

func TestCloseIsIdempotent(t *testing.T) {
	s, h := fixture(t)
	first, e := s.Close(h, "retired", true)
	must(t, e)
	second, e := cli(t, s, "cancel", h, "--note", "again")
	if e != nil {
		t.Fatal(e)
	}
	v, ok := second.(missions.ClosedView)
	if !ok || !v.Already || v.Status != missions.ClosedStatus || v.Handle != h {
		t.Fatalf("second close is not idempotent: %+v", second)
	}
	if v.ClosedAt != first.ClosedAt || v.CloseNote != "retired" {
		t.Fatalf("second close overwrote the record: %+v", v)
	}
}
