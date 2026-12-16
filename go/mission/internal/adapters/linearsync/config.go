package linearsync

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/ports/bus"
)

type Mapping struct {
	Team    string `yaml:"team"`
	Project string `yaml:"project"`
	Channel string `yaml:"channel"`
}

type Config struct {
	Interval time.Duration     `yaml:"interval"`
	Backfill time.Duration     `yaml:"backfill"`
	Mappings []Mapping         `yaml:"mappings"`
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
			return "", fmt.Errorf("linear config path: %w", err)
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "mission", "linear.yaml"), nil
}

func LoadConfig(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, fmt.Errorf("linear config: %w", err)
	}
	if err := yaml.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("linear config %s: %w", path, err)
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
	if len(c.Mappings) == 0 {
		return fmt.Errorf("%w: linear config maps no teams", bus.ErrInvalid)
	}
	if c.Interval < 0 || c.Backfill < 0 {
		return fmt.Errorf("%w: linear interval and backfill must be positive", bus.ErrInvalid)
	}
	channels, targets := map[string]bool{}, map[Mapping]bool{}
	for _, m := range c.Mappings {
		if m.Team == "" {
			return fmt.Errorf("%w: linear mapping for %s names no team", bus.ErrInvalid, m.Channel)
		}
		if err := bus.ValidChannel(m.Channel); err != nil {
			return err
		}
		target := Mapping{Team: m.Team, Project: m.Project}
		if channels[m.Channel] || targets[target] {
			return fmt.Errorf("%w: linear mapping %+v repeats a channel or team/project", bus.ErrInvalid, m)
		}
		channels[m.Channel], targets[target] = true, true
	}
	for _, actor := range c.Users {
		if err := bus.ValidActor(actor); err != nil {
			return err
		}
	}
	return nil
}

func (c Config) teams() []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range c.Mappings {
		if !seen[m.Team] {
			seen[m.Team] = true
			out = append(out, m.Team)
		}
	}
	return out
}

func (c Config) channel(team, project string) (string, bool) {
	fallback, ok := "", false
	for _, m := range c.Mappings {
		switch {
		case m.Team != team:
		case m.Project != "" && m.Project == project:
			return m.Channel, true
		case m.Project == "":
			fallback, ok = m.Channel, true
		}
	}
	return fallback, ok
}

func (c Config) mapping(channel string) (Mapping, bool) {
	for _, m := range c.Mappings {
		if m.Channel == channel {
			return m, true
		}
	}
	return Mapping{}, false
}
