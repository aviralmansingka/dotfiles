package policy

import (
	"fmt"
	"path"
	"strings"
	"time"
)

type GitHub struct {
	Repos       []string            `yaml:"repos"`
	Permissions map[string]string   `yaml:"permissions"`
	Channels    map[string][]string `yaml:"channels"`
}

type Linear struct {
	Teams []string `yaml:"teams"`
}

const TokenMargin = 5 * time.Minute

var DefaultPermissions = map[string]string{"contents": "write", "issues": "write", "pull_requests": "write", "metadata": "read"}

func (p GitHub) Valid(timeout time.Duration) error {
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

func (p GitHub) ReposFor(channel string) []string {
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

func (p GitHub) Perms() map[string]string {
	if len(p.Permissions) > 0 {
		return p.Permissions
	}
	return DefaultPermissions
}
