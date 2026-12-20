package missions

import (
	"sort"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func Finished(status string) bool {
	return status == mission.StatusSucceeded || status == mission.StatusFailed || status == mission.StatusCanceled
}

type MissionList []RecordView

func (s *App) Missions() (MissionList, error) {
	records, e := s.ListViews()
	if e != nil {
		return nil, e
	}
	out := MissionList{}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, r := range records {
		if Finished(r.State.Status) && missionEnd(r.State).Before(cutoff) {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return !Finished(out[i].State.Status) && Finished(out[j].State.Status) })
	return out, nil
}

func missionEnd(s mission.State) time.Time {
	if at, e := time.Parse(time.RFC3339Nano, s.ClosedAt); e == nil {
		return at
	}
	if n := len(s.Sorties); n > 0 && s.Sorties[n-1].Outcome == s.Status {
		if at, e := time.Parse(time.RFC3339Nano, s.Sorties[n-1].Ended); e == nil {
			return at
		}
	}
	var end time.Time
	for _, a := range s.Attempts {
		if at, e := time.Parse(time.RFC3339Nano, a.Ended); e == nil && at.After(end) {
			end = at
		}
	}
	return end
}
