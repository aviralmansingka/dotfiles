package board

import (
	"time"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/ports/tracker"
)

type Source struct {
	Tracker tracker.Tracker
	Vault   *vaultfs.Store
	Bus     *sqlitebus.Store
	Now     func() time.Time
	watch   watchState
}
