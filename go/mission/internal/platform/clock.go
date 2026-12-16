package platform

import (
	"os"
	"sync"
	"time"
)

const ClockEnv = "MISSION_CLOCK"

var clockOffset = sync.OnceValue(func() time.Duration { return offsetFor(os.Getenv(ClockEnv), time.Now()) })

func offsetFor(start string, real time.Time) time.Duration {
	if start == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, start, time.Local); err == nil {
			return t.Sub(real)
		}
	}
	return 0
}

func Now() time.Time { return time.Now().Add(clockOffset()) }
