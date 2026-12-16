package platform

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
			t.Errorf("%s=%q: %v, want %v", ClockEnv, start, got, want)
		}
	}
	if d := Now().Sub(time.Now()); d < -time.Second || d > time.Second {
		t.Fatalf("with %s unset the clock is off by %v", ClockEnv, d)
	}
}
