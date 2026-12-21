package sqlitebus

import (
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/missions/missionstest"
)

func TestMissionsConformance(t *testing.T) {
	missionstest.Run(t, func(t *testing.T) (missionstest.Stores, func(*testing.T) missionstest.Stores) {
		path := filepath.Join(t.TempDir(), "bus.db")
		s := open(t, path)
		return missionstest.Stores{Missions: s, Outbox: s, Repos: s, Projects: s}, func(t *testing.T) missionstest.Stores {
			o := open(t, path)
			return missionstest.Stores{Missions: o, Outbox: o, Repos: o, Projects: o}
		}
	})
}
