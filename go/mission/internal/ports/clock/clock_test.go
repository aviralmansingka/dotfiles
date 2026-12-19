package clock

import (
	"testing"
	"time"
)

func TestClockStartsAtMissionClock(t *testing.T) {
	real := time.Date(2026, 12, 16, 23, 59, 58, 0, time.Local)
	for start, want := range map[string]time.Time{
		"":                     real,
		"2026-01-05T10:00:00":  time.Date(2026, 1, 5, 10, 0, 0, 0, time.Local),
		"2026-01-05T10:00":     time.Date(2026, 1, 5, 10, 0, 0, 0, time.Local),
		"2026-01-05T10:00:00Z": time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC),
		"not a time":           real,
	} {
		if got := real.Add(offsetFor(start, real)); !got.Equal(want) {
			t.Errorf("start %q: %v, want %v", start, got, want)
		}
	}
	if d := Now().Sub(time.Now()); d < -time.Second || d > time.Second {
		t.Fatalf("before Start the clock is off by %v", d)
	}
	t.Cleanup(func() { Start("") })
	Start("2026-01-05T10:00:00")
	if got, want := Now(), time.Date(2026, 1, 5, 10, 0, 0, 0, time.Local); got.Sub(want) < 0 || got.Sub(want) > time.Second {
		t.Fatalf("after Start the clock reads %v, want %v", got, want)
	}
}
