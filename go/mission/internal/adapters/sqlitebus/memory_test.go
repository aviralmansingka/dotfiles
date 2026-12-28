package sqlitebus

import (
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/bus/bustest"
)

func TestMemory(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	bustest.RunMemory(t, s, s)
}
