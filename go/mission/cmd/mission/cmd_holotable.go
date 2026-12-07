package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ui/holotable"
)

const holotableHelp = `Holotable, the chat TUI over the same bus store:
  mission holotable [--as PROFILE] [--demo]   (alias: mission holo)
      Sidebar of Inbox, Activity and channels; messages with a composer row;
      a thread pane. Vim keys: j/k, gg/G, ctrl+d/u; tab or ctrl+h/l between
      panes; enter opens; t toggles the thread; ? lists every binding.
      --demo seeds a fresh temporary store (MISSION_BUS) and removes it on exit.
`

// cmdHolotable runs the chat TUI. It owns the terminal, so it returns an exit
// code; errors before the program starts are reported as a JSON envelope.
func cmdHolotable(a platform.Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		fmt.Print(holotableHelp)
		return 0
	}
	if len(a.Pos) > 1 || len(a.Command) > 0 {
		return emit(nil, mission.Problem("usage", "holotable takes no arguments; see mission holotable --help"))
	}
	actor, err := busActor(busProfile(a))
	if err != nil {
		return emit(nil, err)
	}
	if !platform.Terminal() {
		return emit(nil, mission.Problem("usage", "holotable requires a terminal; use mission read for JSON"))
	}
	ctx := context.Background()
	if a.Has("demo") {
		dir, err := os.MkdirTemp("", "holotable-demo-")
		if err != nil {
			return emit(nil, err)
		}
		defer os.RemoveAll(dir)
		os.Setenv("MISSION_BUS", filepath.Join(dir, "bus.db"))
	}
	s, err := sqlitebus.OpenDefault(ctx)
	if err != nil {
		return emit(nil, busCLIError(err))
	}
	defer s.Close()
	if a.Has("demo") {
		if err := holotable.SeedDemo(ctx, s); err != nil {
			return emit(nil, busCLIError(err))
		}
	}
	if err := holotable.Run(ctx, s, actor); err != nil {
		return emit(nil, err)
	}
	return 0
}
