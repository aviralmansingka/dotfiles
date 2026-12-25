package dispatch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/grant"
)

type GitHubPolicy struct {
	Repos       []string            `yaml:"repos"`
	Permissions map[string]string   `yaml:"permissions"`
	Channels    map[string][]string `yaml:"channels"`
}

type LinearPolicy struct {
	Teams []string `yaml:"teams"`
}

const TokenMargin = 5 * time.Minute

var DefaultPermissions = map[string]string{"contents": "write", "issues": "write", "pull_requests": "write", "metadata": "read"}

func (p GitHubPolicy) valid(timeout time.Duration) error {
	for pattern := range p.Channels {
		if _, err := path.Match(pattern, ""); err != nil || pattern == "" {
			return fmt.Errorf("channel pattern %q is not a channel or glob", pattern)
		}
	}
	for _, r := range p.Repos {
		if r == "" || strings.Count(r, "/") > 1 {
			return fmt.Errorf("repo %q is not NAME or OWNER/NAME", r)
		}
	}
	if (len(p.Repos) > 0 || len(p.Channels) > 0) && timeout > time.Hour-TokenMargin {
		return fmt.Errorf("installation tokens last an hour, so timeout must stay under %s", time.Hour-TokenMargin)
	}
	return nil
}

func (p GitHubPolicy) ReposFor(channel string) []string {
	if repos, ok := p.Channels[channel]; ok {
		return repos
	}
	best, repos := -1, p.Repos
	for pattern, r := range p.Channels {
		if ok, _ := path.Match(pattern, channel); ok && len(pattern) > best {
			best, repos = len(pattern), r
		}
	}
	return repos
}

func (p GitHubPolicy) Perms() map[string]string {
	if len(p.Permissions) > 0 {
		return p.Permissions
	}
	return DefaultPermissions
}

var ErrNoLinearTeams = errors.New("linear token: the dispatch config's linear: section lists no teams agents may use")

func Withheld(key string) bool {
	return strings.HasPrefix(key, "MISSION_GITHUB_APP_") || key == "MISSION_GITHUB_INSTALLATION_ID" ||
		strings.HasPrefix(key, "MISSION_LINEAR_") || strings.HasPrefix(key, "MISSION_R2_") || strings.HasPrefix(key, "MISSION_SLACK_") ||
		key == "MISSION_BUS_TOKENS"
}

func (d *Dispatcher) Logins(ctx context.Context, actor, channel string) (env map[string]string, expires time.Time, err error) {
	until := time.Now().Add(d.cfg.Timeout)
	env = map[string]string{}
	issue := func(name string, iss grant.Issuer, r grant.Request) error {
		g, err := iss.Issue(ctx, r)
		if err != nil {
			return fmt.Errorf("%s token: %w", name, err)
		}
		if g.Expires.Before(until) {
			return fmt.Errorf("%s token expires at %s, before this turn's %s timeout ends", name, g.Expires.UTC().Format(time.RFC3339), d.cfg.Timeout)
		}
		maps.Copy(env, g.Env)
		if expires.IsZero() || g.Expires.Before(expires) {
			expires = g.Expires
		}
		return nil
	}
	var errs []error
	if repos := d.cfg.GitHub.ReposFor(channel); d.GitHub != nil && len(repos) > 0 {
		errs = append(errs, issue("github", d.GitHub, grant.Request{Actor: actor, Channel: channel, Repos: repos, Permissions: d.cfg.GitHub.Perms(), Until: until}))
	}
	if d.Linear != nil && len(d.cfg.Linear.Teams) == 0 {
		errs = append(errs, ErrNoLinearTeams)
	} else if d.Linear != nil {
		errs = append(errs, issue("linear", d.Linear, grant.Request{Actor: actor, Channel: channel, Teams: d.cfg.Linear.Teams, Until: until}))
	}
	return env, expires, errors.Join(errs...)
}

func withGrants(env []string, granted map[string]string) []string {
	if len(granted) == 0 {
		return env
	}
	env = slices.DeleteFunc(env, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		_, ok := granted[k]
		return ok
	})
	for _, k := range slices.Sorted(maps.Keys(granted)) {
		env = append(env, k+"="+granted[k])
	}
	return env
}
