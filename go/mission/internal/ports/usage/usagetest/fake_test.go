package usagetest

import (
	"testing"

	"mission.local/prototype/internal/ports/usage"
)

func TestFakeConformance(t *testing.T) {
	Run(t, func(t *testing.T) (usage.Store, func(*testing.T) usage.Store) {
		f := NewFake()
		return f, func(*testing.T) usage.Store { return f }
	})
}
