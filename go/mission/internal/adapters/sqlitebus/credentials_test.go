package sqlitebus

import (
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/grant/granttest"
)

func TestCredentialsSwapByVersion(t *testing.T) {
	granttest.RunVault(t, open(t, filepath.Join(t.TempDir(), "bus.db")))
}
