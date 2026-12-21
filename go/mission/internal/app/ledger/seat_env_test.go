package ledger

import (
	"strings"
	"testing"
)

func TestSeatsKeepARemoteBusURLAsIs(t *testing.T) {
	t.Setenv("MISSION_BUS", "https://bus.example")
	if env := StateEnv(t.TempDir()); !strings.Contains(strings.Join(env, "\n"), "MISSION_BUS=https://bus.example") {
		t.Errorf("StateEnv() = %v", env)
	}
}

func TestSeatsNeverCarryTheDatabasePassword(t *testing.T) {
	t.Setenv("MISSION_BUS", "postgresql://u:secret@db.example/mission")
	if env := StateEnv(t.TempDir()); strings.Contains(strings.Join(env, "\n"), "secret") {
		t.Errorf("StateEnv() = %v", env)
	}
}
