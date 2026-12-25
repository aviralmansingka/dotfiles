package views

import (
	"sort"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type MissionList []ledger.RecordView

func (s *Views) ListViews() ([]ledger.RecordView, error) {
	recs, e := s.Ledger.List()
	if e != nil {
		return nil, e
	}
	out := make([]ledger.RecordView, 0, len(recs))
	for _, r := range recs {
		v := ledger.View(r)
		v.PendingAsks = s.Asks.Count(r)
		out = append(out, v)
	}
	return out, nil
}

func (s *Views) Missions() (MissionList, error) {
	records, e := s.ListViews()
	if e != nil {
		return nil, e
	}
	out := MissionList{}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, r := range records {
		if r.State.Status.Finished() && missionEnd(r.State).Before(cutoff) {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return !out[i].State.Status.Finished() && out[j].State.Status.Finished() })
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

func (s *Views) Ready(repo string) ([]mission.Work, error) {
	recs, e := s.Ledger.List()
	if e != nil {
		return nil, e
	}
	out := []mission.Work{}
	for _, r := range recs {
		if repo != "" && r.Mission.Repo != repo {
			continue
		}
		if r.State.Status == ledger.ClosedStatus {
			continue
		}
		ready := mission.ReadySteps(r.Mission, r.State)
		if len(ready) == 0 {
			continue
		}
		rr, e := s.Repos.Repo(r.Mission.Repo)
		if e != nil {
			return nil, e
		}
		for _, st := range ready {
			out = append(out, mission.Work{Handle: r.Handle, Title: r.Mission.Title, Step: st, Goal: r.Mission.Goal, Cwd: rr.Bindings[s.Host.Machine()]})
		}
	}
	return out, nil
}
