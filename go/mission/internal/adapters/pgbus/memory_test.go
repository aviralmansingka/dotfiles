package pgbus

import (
	"testing"

	"mission.local/prototype/internal/ports/bus/bustest"
)

func TestMemory(t *testing.T) {
	s := open(t, ScratchURL(t))
	bustest.RunMemory(t, s, s)
}
