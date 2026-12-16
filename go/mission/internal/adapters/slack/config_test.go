package slack

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestLoadConfigFromXDG(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path, err := ConfigPath()
	if err != nil || path != filepath.Join(dir, "mission", "slack.yaml") {
		t.Fatalf("path = %q, %v", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("channels: {C0123: general, C0456: commander}\nusers: {U0456: aviral}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(path)
	if err != nil || c.Channels["C0456"] != "commander" || c.Users["U0456"] != "aviral" {
		t.Fatalf("config = %+v, %v", c, err)
	}
}

func TestConfigRejectsAmbiguousMaps(t *testing.T) {
	for _, c := range []Config{
		{},
		{Channels: map[string]string{"C1": "general", "C2": "general"}},
		{Channels: map[string]string{"C1": "general"}, Users: map[string]string{"U1": "aviral", "U2": "aviral"}},
		{Channels: map[string]string{"C1": "general"}, Users: map[string]string{"U1": "a/b/c"}},
		{Channels: map[string]string{"C1": "bad channel"}},
	} {
		if err := c.Validate(); !errors.Is(err, bus.ErrInvalid) {
			t.Errorf("Validate(%+v) = %v", c, err)
		}
	}
}
