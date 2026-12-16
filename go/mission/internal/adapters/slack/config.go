package slack

import (
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/ports/bus"
)

type Config struct {
	Channels map[string]string `yaml:"channels"`
	Users    map[string]string `yaml:"users"`
}

func ConfigPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("slack config path: %w", err)
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "mission", "slack.yaml"), nil
}

func LoadConfig(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, fmt.Errorf("slack config: %w", err)
	}
	if err := yaml.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("slack config %s: %w", path, err)
	}
	return c, c.Validate()
}

func (c Config) Validate() error {
	if len(c.Channels) == 0 {
		return fmt.Errorf("%w: slack config maps no channels", bus.ErrInvalid)
	}
	if err := unique(c.Channels, "channel", bus.ValidChannel); err != nil {
		return err
	}
	return unique(c.Users, "actor", bus.ValidActor)
}

func unique(m map[string]string, kind string, valid func(string) error) error {
	seen := map[string]string{}
	for id, v := range m {
		if err := valid(v); err != nil {
			return err
		}
		if other, dup := seen[v]; dup {
			return fmt.Errorf("%w: slack %s and %s both map to %s %q", bus.ErrInvalid, other, id, kind, v)
		}
		seen[v] = id
	}
	return nil
}

func invert(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[v] = k
	}
	return out
}
