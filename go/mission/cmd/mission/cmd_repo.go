package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"mission.local/prototype/internal/adapters/github"
	"mission.local/prototype/internal/domain/mission"
)

func cmdRepo(a Args, s *app) (any, error) {
	switch a.At(1) {
	case "add":
		if !a.Has("checkout") {
			return nil, mission.Problem("usage", "repo add requires --checkout")
		}
		settings, err := trackerSettings(a)
		if err != nil {
			return nil, err
		}
		current, missing := s.Store.Repo(a.At(2))
		if settings.Tracker == "" && missing != nil {
			if settings, err = inferTracker(a.At(2), a.Get("remote")); err != nil {
				return nil, err
			}
		}
		if settings, err = readOnly(a, settings, current.TrackerSettings); err != nil {
			return nil, err
		}
		return s.Store.AddRepo(a.At(2), a.Get("checkout"), a.Get("remote"), settings)
	case "list":
		return s.Store.Repos()
	}
	return nil, mission.Problem("usage", "use repo add or repo list")
}

func readOnly(a Args, next, current mission.TrackerSettings) (mission.TrackerSettings, error) {
	if a.Flags["read-only"] == nil {
		next.ReadOnly = current.ReadOnly && next.Tracker != "none"
		return next, nil
	}
	if next.Tracker == "" {
		next = current
	}
	if next.Tracker != "github" && next.Tracker != "linear" {
		return next, mission.Problem("usage", "--read-only requires a repo tracked in GitHub or Linear")
	}
	switch a.Get("read-only") {
	case "yes":
		next.ReadOnly = true
	case "no":
		next.ReadOnly = false
	default:
		return next, mission.Problem("usage", "--read-only must be yes or no")
	}
	return next, nil
}

func trackerSettings(a Args) (mission.TrackerSettings, error) {
	cfg := mission.TrackerSettings{Tracker: a.Get("tracker"), GitHubRepo: a.Get("github-repo"), LinearTeam: strings.TrimSpace(a.Get("linear-team"))}
	if cfg.Tracker != "github" && a.Flags["github-repo"] != nil {
		return cfg, mission.Problem("usage", "--github-repo requires --tracker github")
	}
	if cfg.Tracker != "linear" && (a.Flags["linear-team"] != nil || a.Flags["linear-state"] != nil) {
		return cfg, mission.Problem("usage", "Linear options require --tracker linear")
	}
	switch cfg.Tracker {
	case "none":
	case "github":
		if !github.ValidRepo(cfg.GitHubRepo) {
			return cfg, mission.Problem("usage", "--tracker github requires --github-repo OWNER/REPO")
		}
	case "linear":
		if cfg.LinearTeam == "" {
			return cfg, mission.Problem("usage", "--tracker linear requires --linear-team KEY_OR_ID")
		}
		cfg.LinearStates = map[string]string{}
		for _, pair := range a.Flags["linear-state"] {
			status, name, _ := strings.Cut(pair, "=")
			if !slices.Contains(mission.Statuses, mission.MissionStatus(status)) || strings.TrimSpace(name) == "" {
				names := make([]string, len(mission.Statuses))
				for i, s := range mission.Statuses {
					names[i] = string(s)
				}
				return cfg, mission.Problem("usage", "--linear-state needs STATUS=NAME; use one of %s", strings.Join(names, ", "))
			}
			cfg.LinearStates[status] = strings.TrimSpace(name)
		}
	default:
		if a.Flags["tracker"] != nil {
			return cfg, mission.Problem("usage", "--tracker must be github, linear or none")
		}
	}
	return cfg, nil
}

var githubRemote = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)

func inferTracker(slug, remote string) (mission.TrackerSettings, error) {
	owner := strings.TrimSpace(os.Getenv("MISSION_GITHUB_OWNER"))
	if m := githubRemote.FindStringSubmatch(strings.TrimSpace(remote)); m != nil && owner != "" && strings.EqualFold(m[1], owner) {
		cfg := mission.TrackerSettings{Tracker: "github", GitHubRepo: m[1] + "/" + m[2]}
		fmt.Fprintf(os.Stderr, "%s missions go to GitHub %s, inferred from --remote; pass --tracker to choose otherwise\n", slug, cfg.GitHubRepo)
		return cfg, nil
	}
	return mission.TrackerSettings{}, mission.Problem("usage", "choose where %s missions live with --tracker github --github-repo OWNER/REPO, --tracker linear --linear-team KEY, or --tracker none; a --remote under MISSION_GITHUB_OWNER picks GitHub", slug)
}
