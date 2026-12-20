package main

import (
	"mission.local/prototype/internal/domain/mission"
)

func cmdChecks(a Args, s *app) (any, error) { return mission.CheckCatalog(), nil }

func cmdVerify(a Args, s *app) (any, error) { return s.verifier().CheckRun(handleArg(a), runArg(a)) }
