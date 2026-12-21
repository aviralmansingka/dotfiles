package pgbus

import (
	"testing"

	"mission.local/prototype/internal/ports/grant/granttest"
)

func TestCredentialsSwapByVersion(t *testing.T) {
	granttest.RunVault(t, open(t, ScratchURL(t)))
}
