package sortie

import (
	"net/url"
	"strconv"
	"strings"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type Parking struct{ *Sorties }

func (s Parking) Park(h, target, note, every, actor string) (ledger.RecordView, error) {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return ledger.RecordView{}, e
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return ledger.RecordView{}, mission.Problem("usage", "park needs something to wait for: mission park %s --on TARGET --note TEXT", r.Handle)
	}
	target, e = parkTarget(s.Sorties, r, target)
	if e != nil {
		return ledger.RecordView{}, e
	}
	if every != "" {
		if _, e = mission.ParseCheckEvery(every); e != nil {
			return ledger.RecordView{}, e
		}
	}
	rec, e := s.move(h, actor, mission.Move{Event: "park", Target: target, Note: ledger.TrimNote(note), Every: every}, nil)
	return ledger.View(rec), e
}

func (s Parking) Unpark(h, note, actor string) (ledger.RecordView, error) {
	rec, e := s.move(h, actor, mission.Move{Event: "unpark", Note: ledger.TrimNote(note)}, nil)
	return ledger.View(rec), e
}

func parkTarget(s *Sorties, r mission.Record, target string) (string, error) {
	switch {
	case strings.HasPrefix(target, "#"):
		n := strings.TrimPrefix(target, "#")
		if v, e := strconv.Atoi(n); e != nil || v < 1 {
			return "", mission.Problem("invalid_target", "park target %q is not a GitHub issue or pull request number", target)
		}
		repo, e := s.Ledger.Repos.Repo(r.Mission.Repo)
		if e != nil {
			return "", e
		}
		if repo.GitHubRepo == "" {
			return "", mission.Problem("invalid_target", "%s has no GitHub repository for %s; use a mission handle or a full GitHub URL", r.Mission.Repo, target)
		}
		return target, nil
	case strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://"):
		u, e := url.Parse(target)
		if e != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return "", mission.Problem("invalid_target", "park target %q is not a GitHub issue or pull request URL", target)
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) != 4 || parts[0] == "" || parts[1] == "" || (parts[2] != "issues" && parts[2] != "pull") {
			return "", mission.Problem("invalid_target", "park target %q is not a GitHub issue or pull request URL", target)
		}
		if n, e := strconv.Atoi(parts[3]); e != nil || n < 1 {
			return "", mission.Problem("invalid_target", "park target %q is not a GitHub issue or pull request URL", target)
		}
		return target, nil
	}
	repo, slug, e := mission.SplitHandle(target)
	if e != nil {
		return "", mission.Problem("invalid_target", "park target %q must be a mission handle, #N, or a GitHub issue or pull request URL", target)
	}
	targetHandle := repo + "/" + slug
	if targetHandle == r.Handle {
		return "", mission.Problem("invalid_target", "%s cannot park on itself", r.Handle)
	}
	other, e := s.Ledger.Load(targetHandle)
	if e != nil {
		return "", e
	}
	if other.State.Status == mission.StatusParked && other.State.Parked != nil && other.State.Parked.Target == r.Handle {
		return "", mission.Problem("invalid_target", "%s is parked on %s; they cannot wait for each other", r.Handle, targetHandle)
	}
	return targetHandle, nil
}
