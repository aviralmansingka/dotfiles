package pgbus

import (
	"testing"

	"mission.local/prototype/internal/ports/usage"
	"mission.local/prototype/internal/ports/usage/usagetest"
)

func TestUsageConformance(t *testing.T) {
	usagetest.Run(t, func(t *testing.T) (usage.Store, func(*testing.T) usage.Store) {
		path := ScratchURL(t)
		s := open(t, path)
		return s, func(t *testing.T) usage.Store { return open(t, path) }
	})
}
