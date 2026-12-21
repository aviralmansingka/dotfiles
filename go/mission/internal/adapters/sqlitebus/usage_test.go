package sqlitebus

import (
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/usage"
	"mission.local/prototype/internal/ports/usage/usagetest"
)

func TestUsageConformance(t *testing.T) {
	usagetest.Run(t, func(t *testing.T) (usage.Store, func(*testing.T) usage.Store) {
		path := filepath.Join(t.TempDir(), "bus.db")
		s := open(t, path)
		return s, func(t *testing.T) usage.Store { return open(t, path) }
	})
}
