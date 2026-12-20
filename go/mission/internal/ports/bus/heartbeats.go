package bus

import "time"

type Heartbeats interface {
	Beat(run string, at time.Time) error
	LastBeat(run string) (time.Time, bool, error)
}
