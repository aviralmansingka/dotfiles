package main

import "mission.local/prototype/internal/platform"

func cmdPlan(a platform.Args, s *App) (any, error) {
	return s.plan(a.At(1), platform.Fallback(a.Get("mux"), "rex"), a.Get("launch-id"))
}
