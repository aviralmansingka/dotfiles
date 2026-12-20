package main

import (
	"slices"
	"strings"

	"mission.local/prototype/internal/adapters/github"
	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
)

func cmdRepo(a Args, s *missions.App) (any, error) {
	switch a.At(1) {
	case "add":
		if !a.Has("checkout") {
			return nil, mission.Problem("usage", "repo add requires --checkout")
		}
		settings, err := trackerSettings(a)
		if err != nil {
			return nil, err
		}
		return s.Repos.AddRepo(a.At(2), a.Get("checkout"), a.Get("remote"), settings)
	case "list":
		return s.Repos.Repos()
	}
	return nil, mission.Problem("usage", "use repo add or repo list")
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
	case "vault":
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
			return cfg, mission.Problem("usage", "--tracker must be vault, github or linear")
		}
	}
	return cfg, nil
}
