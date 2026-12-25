package main

import (
	"context"
	"os"
	"time"

	"mission.local/prototype/internal/adapters/githubapp"
	dispatchapp "mission.local/prototype/internal/app/dispatch"
	"mission.local/prototype/internal/app/doctor"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/grant"
)

func githubIssuer() (grant.Issuer, error) {
	id, inst, key := os.Getenv("MISSION_GITHUB_APP_ID"), os.Getenv("MISSION_GITHUB_INSTALLATION_ID"), os.Getenv("MISSION_GITHUB_APP_PRIVATE_KEY")
	if id == "" && inst == "" && key == "" {
		return nil, nil
	}
	if id == "" || inst == "" || key == "" {
		return nil, mission.Problem("usage", "the GitHub App needs MISSION_GITHUB_APP_ID, MISSION_GITHUB_INSTALLATION_ID and MISSION_GITHUB_APP_PRIVATE_KEY together")
	}
	k, err := githubapp.ParseKey(key)
	if err != nil {
		return nil, mission.Problem("usage", "MISSION_GITHUB_APP_PRIVATE_KEY: %v", err)
	}
	return &githubapp.App{ID: id, Installation: inst, Key: k, BaseURL: os.Getenv("MISSION_GITHUB_API_URL")}, nil
}

func grantChecks(ctx context.Context, cfg dispatchapp.Config, cfgErr error) ([]doctor.Grant, func()) {
	until := time.Now().Add(cfg.Timeout)
	var out []doctor.Grant
	gh, err := githubIssuer()
	switch {
	case err != nil:
		out = append(out, doctor.Grant{Name: "github", Err: err})
	case gh == nil:
	case cfgErr != nil:
		out = append(out, doctor.Grant{Name: "github", Err: cfgErr})
	case len(cfg.GitHub.Repos) == 0:
		out = append(out, doctor.Grant{Name: "github", Err: mission.Problem("usage", "the dispatch config lists no github repos for a turn outside a mapped channel")})
	default:
		out = append(out, doctor.Grant{Name: "github", Issuer: gh, Request: grant.Request{Repos: cfg.GitHub.Repos, Permissions: cfg.GitHub.Perms(), Until: until}})
	}
	done := func() {}
	if !linearConfigured() {
		return out, done
	}
	vault, closeVault, err := linearVault(ctx)
	done = closeVault
	var lin grant.Issuer
	if err == nil {
		lin, err = linearIssuer(vault)
	}
	if err != nil {
		return append(out, doctor.Grant{Name: "linear", Err: err}), done
	}
	if cfgErr == nil && len(cfg.Linear.Teams) == 0 {
		cfgErr = dispatchapp.ErrNoLinearTeams
	}
	return append(out, doctor.Grant{Name: "linear", Issuer: lin, Err: cfgErr, Request: grant.Request{Teams: cfg.Linear.Teams, Until: until}}), done
}
