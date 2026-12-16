package githubsync

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/ports/bus"
)

type Repo struct {
	Repo     string `yaml:"repo"`
	Channel  string `yaml:"channel"`
	Outbound bool   `yaml:"outbound"`
}

type Config struct {
	Interval time.Duration     `yaml:"interval"`
	Backfill time.Duration     `yaml:"backfill"`
	Repos    []Repo            `yaml:"repos"`
	Users    map[string]string `yaml:"users"`
}

const (
	DefaultInterval = time.Minute
	DefaultBackfill = 14 * 24 * time.Hour
)

func ConfigPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("github config path: %w", err)
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "mission", "github.yaml"), nil
}

func LoadConfig(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, fmt.Errorf("github config: %w", err)
	}
	if err := yaml.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("github config %s: %w", path, err)
	}
	if c.Interval == 0 {
		c.Interval = DefaultInterval
	}
	if c.Backfill == 0 {
		c.Backfill = DefaultBackfill
	}
	return c, c.Validate()
}

func (c Config) Validate() error {
	if len(c.Repos) == 0 {
		return fmt.Errorf("%w: github config maps no repos", bus.ErrInvalid)
	}
	if c.Interval < 0 || c.Backfill < 0 {
		return fmt.Errorf("%w: github interval and backfill must be positive", bus.ErrInvalid)
	}
	seen := map[string]bool{}
	for _, r := range c.Repos {
		owner, name, ok := strings.Cut(r.Repo, "/")
		if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return fmt.Errorf("%w: github repo %q (want owner/name)", bus.ErrInvalid, r.Repo)
		}
		if seen[r.Repo] {
			return fmt.Errorf("%w: github repo %s is mapped twice", bus.ErrInvalid, r.Repo)
		}
		seen[r.Repo] = true
		if err := bus.ValidChannel(r.Channel); err != nil {
			return err
		}
	}
	for _, actor := range c.Users {
		if err := bus.ValidActor(actor); err != nil {
			return err
		}
	}
	return nil
}
