package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/relocate"
	"mission.local/prototype/internal/domain/mission"
)

const importHelp = `Move a file bus to Postgres and R2:
  mission import [--from BUS.DB] [--state-dir PATH] [--dry-run]
      Copies every message, mission and cursor in BUS.DB (default
      ~/.local/state/mission/bus.db), with the same ids, into the empty
      Postgres bus MISSION_BUS names, and its attachments and mission evidence
      into the bucket MISSION_R2_* names. It reads the copy back before
      committing, keeps a backup beside BUS.DB, and then closes BUS.DB so
      nothing can write to it again. --dry-run does the copy and rolls it
      back, and uploads nothing. Running it again after an interruption is safe.
`

func cmdImport(a Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		fmt.Print(importHelp)
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rep, err := runImport(ctx, a)
	if err != nil {
		return emit(nil, ledger.BusError(err))
	}
	return emit(rep, nil)
}

func runImport(ctx context.Context, a Args) (relocate.Report, error) {
	var none relocate.Report
	for k := range a.Flags {
		if k != "from" && k != "state-dir" && k != "dry-run" && k != "json" && k != "as" {
			return none, mission.Problem("usage", "import does not take --%s", k)
		}
	}
	if len(a.Pos) != 1 {
		return none, mission.Problem("usage", "mission import [--from BUS.DB] [--state-dir PATH] [--dry-run]")
	}
	dsn := os.Getenv("MISSION_BUS")
	if !pgbus.IsURL(dsn) {
		return none, mission.Problem("usage", "set MISSION_BUS to the postgres:// URL to import into")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return none, err
	}
	from, err := filepath.Abs(cmp.Or(a.Get("from"), sqlitebus.HomePath(home)))
	if err != nil {
		return none, err
	}
	if _, err := os.Stat(from); err != nil {
		return none, mission.Problem("not_found", "no bus to import: %v", err)
	}
	r2, err := blobstore.R2FromEnv()
	if err != nil {
		return none, err
	}
	if r2 == nil {
		return none, mission.Problem("usage", "set the MISSION_R2_* values: attachments and evidence go to R2")
	}
	state, err := statefs.Open(statePath(a))
	if err != nil {
		return none, err
	}
	source, err := openSQLite(ctx, from)
	if err != nil {
		return none, err
	}
	defer source.Close()
	target, err := openPostgres(ctx, dsn)
	if err != nil {
		return none, err
	}
	defer target.Close()
	m := &relocate.Mover{Source: source, Files: blobstore.Dir(from + ".files"), State: state, Target: target, Bucket: r2, To: doctorWhere(dsn)}
	return m.Run(ctx, a.Has("dry-run"))
}
