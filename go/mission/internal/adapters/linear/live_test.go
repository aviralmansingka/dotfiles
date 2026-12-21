package linear

import (
	"crypto/rand"
	"os"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/missions/missionstest"
)

func TestLinearLive(t *testing.T) {
	if os.Getenv("MISSION_LINEAR_LIVE") != "1" {
		t.Skip("set MISSION_LINEAR_LIVE=1 to publish, project and close a scratch mission")
	}
	team := strings.TrimSpace(os.Getenv("MISSION_LINEAR_SCRATCH_TEAM"))
	if team == "" {
		t.Fatal("set MISSION_LINEAR_SCRATCH_TEAM to a scratch team key or UUID")
	}
	missionstest.RunLive(t, &Specs{Team: team, Owner: os.Getenv("MISSION_LINEAR_OWNER")}, strings.ToLower(rand.Text()))
}
