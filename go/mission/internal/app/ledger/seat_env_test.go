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

func TestSeatsActAsTheUserWhoOpenedThem(t *testing.T) {
	t.Setenv("MISSION_USER", "owner")
	if env := StateEnv(t.TempDir()); !strings.Contains(strings.Join(env, "\n"), "MISSION_USER=owner") {
		t.Errorf("StateEnv() = %v", env)
	}
	t.Setenv("MISSION_USER", "")
	if env := StateEnv(t.TempDir()); strings.Contains(strings.Join(env, "\n"), "MISSION_USER") {
		t.Errorf("StateEnv() = %v", env)
	}
}

func TestSeatsNeverCarryTheDatabasePassword(t *testing.T) {
	t.Setenv("MISSION_BUS", "postgresql://u:secret@db.example/mission")
	if env := StateEnv(t.TempDir()); strings.Contains(strings.Join(env, "\n"), "secret") {
		t.Errorf("StateEnv() = %v", env)
	}
}

func TestSeatsReachABusWithFilesInR2ThroughItsServer(t *testing.T) {
	t.Setenv("MISSION_BUS", "/lab/bus.db")
	if env := StateEnv(t.TempDir()); !strings.Contains(strings.Join(env, "\n"), "MISSION_BUS=/lab/bus.db") {
		t.Errorf("StateEnv() = %v", env)
	}
	t.Setenv("MISSION_R2_BUCKET", "files")
	if env := StateEnv(t.TempDir()); strings.Contains(strings.Join(env, "\n"), "MISSION_BUS=") {
		t.Errorf("StateEnv() = %v", env)
	}
}
