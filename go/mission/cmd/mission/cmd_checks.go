package main

import (
	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
)

func cmdChecks(a Args, s *missions.App) (any, error) { return mission.CheckCatalog(), nil }

func cmdVerify(a Args, s *missions.App) (any, error) { return s.CheckRun(handleArg(a), runArg(a)) }
