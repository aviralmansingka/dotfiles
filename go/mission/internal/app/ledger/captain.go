package ledger

import (
	"fmt"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

const captainPrefix = "captain-"

var LiveWindow = 2 * time.Minute

func CaptainName(r mission.Record) string { return captainPrefix + r.Mission.Slug }

func CaptainBeat(r mission.Record) string {
	return fmt.Sprintf("captain/%s/%d", r.Handle, r.State.Sortie)
}

func Relieved(r mission.Record, n int) bool {
	switch r.State.Status {
	case mission.StatusStopped, mission.StatusFailed, mission.StatusCanceled:
		return true
	}
	return r.State.Sortie != n
}

func Span(d time.Duration) string {
	s := d.String()
	if d >= time.Second {
		s = d.Round(time.Second).String()
	}
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
