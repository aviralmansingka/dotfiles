package settle

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/pulls"
)

type Settler struct {
	Ledger *ledger.Ledger
	Reads  pulls.Reader
}

func (s *Settler) Pass(ctx context.Context) error {
	records, err := s.Ledger.List()
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range records {
		if r.AwaitsMerge() {
			done, err := s.merging(ctx, r)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", r.Handle, err))
			}
			if done {
				continue
			}
		}
		if r.State.Status != mission.StatusParked || r.State.Parked == nil {
			continue
		}
		reason, settled, err := s.settled(ctx, records, r)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Handle, err))
			continue
		}
		if !settled {
			continue
		}
		if err := s.unpark(r.Handle, r.State.Parked.Target, reason); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Handle, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Settler) settled(ctx context.Context, records []mission.Record, r mission.Record) (string, bool, error) {
	target := r.State.Parked.Target
	if strings.HasPrefix(target, "#") || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		return s.settledGitHub(ctx, records, r, target)
	}
	other, err := s.Ledger.Load(target)
	if err != nil {
		return "", false, err
	}
	return s.missionSettled(ctx, other)
}

func (s *Settler) missionSettled(ctx context.Context, r mission.Record) (string, bool, error) {
	switch r.State.Status {
	case mission.StatusCanceled:
		return r.Handle + " was canceled", true, nil
	case mission.StatusSucceeded:
		if pr := r.State.PullRequest; pr != nil {
			if pr.URL != "" {
				return s.pullSettled(ctx, pr.URL)
			}
			if pr.Number > 0 {
				repo, err := s.Ledger.Repos.Repo(r.Mission.Repo)
				if err != nil {
					return "", false, err
				}
				if repo.GitHubRepo != "" {
					item, err := s.read(ctx, repo.GitHubRepo, pr.Number)
					if err != nil {
						return "", false, err
					}
					reason := pullReason(pr.Number, item)
					return reason, reason != "", nil
				}
			}
		}
		return r.Handle + " succeeded", true, nil
	}
	return "", false, nil
}

func (s *Settler) pullSettled(ctx context.Context, raw string) (string, bool, error) {
	repo, number, err := githubRef(raw, "")
	if err != nil {
		return "", false, err
	}
	item, err := s.read(ctx, repo, number)
	if err != nil {
		return "", false, err
	}
	reason := pullReason(number, item)
	return reason, reason != "", nil
}

func (s *Settler) settledGitHub(ctx context.Context, records []mission.Record, r mission.Record, target string) (string, bool, error) {
	defaultRepo := ""
	if strings.HasPrefix(target, "#") {
		repo, err := s.Ledger.Repos.Repo(r.Mission.Repo)
		if err != nil {
			return "", false, err
		}
		defaultRepo = repo.GitHubRepo
		if defaultRepo == "" {
			return "", false, mission.Problem("invalid_target", "%s has no GitHub repository for %s", r.Mission.Repo, target)
		}
	}
	repo, number, err := githubRef(target, defaultRepo)
	if err != nil {
		return "", false, err
	}
	if other, ok := ticketMission(records, repo, number); ok {
		return s.missionSettled(ctx, other)
	}
	item, err := s.read(ctx, repo, number)
	if err != nil {
		return "", false, err
	}
	if item.Pull {
		reason := pullReason(number, item)
		return reason, reason != "", nil
	}
	if item.Closed {
		return "#" + strconv.Itoa(number) + " was closed", true, nil
	}
	return "", false, nil
}

func pullReason(number int, item pulls.Item) string {
	label := "#" + strconv.Itoa(number)
	switch {
	case item.Merged:
		return label + " merged"
	case item.Closed:
		return label + " was closed without merging"
	}
	return ""
}

func (s *Settler) read(ctx context.Context, repo string, number int) (pulls.Item, error) {
	if s.Reads == nil {
		return pulls.Item{}, mission.Problem("github_read_failed", "no GitHub reader is configured")
	}
	return s.Reads.Read(ctx, repo, number)
}

func ticketMission(records []mission.Record, repo string, number int) (mission.Record, bool) {
	for _, r := range records {
		t := r.State.Ticket
		if t == nil || t.Tracker != "github" || t.ID != strconv.Itoa(number) {
			continue
		}
		if t.URL != "" {
			trepo, tnum, err := githubRef(t.URL, "")
			if err != nil || tnum != number || !strings.EqualFold(trepo, repo) {
				continue
			}
		}
		return r, true
	}
	return mission.Record{}, false
}

func githubRef(raw, defaultRepo string) (string, int, error) {
	if strings.HasPrefix(raw, "#") {
		n, err := strconv.Atoi(strings.TrimPrefix(raw, "#"))
		if err != nil || n < 1 {
			return "", 0, mission.Problem("invalid_target", "park target %q is not a GitHub issue or pull request number", raw)
		}
		if defaultRepo == "" {
			return "", 0, mission.Problem("invalid_target", "park target %q has no GitHub repository", raw)
		}
		return defaultRepo, n, nil
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
		return "", 0, mission.Problem("invalid_target", "park target %q is not a GitHub issue or pull request URL", raw)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 || parts[0] == "" || parts[1] == "" || (parts[2] != "issues" && parts[2] != "pull") {
		return "", 0, mission.Problem("invalid_target", "park target %q is not a GitHub issue or pull request URL", raw)
	}
	n, err := strconv.Atoi(parts[3])
	if err != nil || n < 1 {
		return "", 0, mission.Problem("invalid_target", "park target %q is not a GitHub issue or pull request URL", raw)
	}
	return parts[0] + "/" + parts[1], n, nil
}

func (s *Settler) unpark(handle, target, reason string) error {
	_, err := s.Ledger.Update(handle, func(r *mission.Record) error {
		if r.State.Status != mission.StatusParked || r.State.Parked == nil || r.State.Parked.Target != target {
			return mission.ErrNoWrite
		}
		st, e := mission.Transition(*r, mission.Move{Event: "unpark", Note: reason}, "general")
		if e != nil {
			return e
		}
		r.State = st
		return nil
	})
	return err
}
