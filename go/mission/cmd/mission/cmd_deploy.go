package main

import "mission.local/prototype/internal/platform"

func cmdDeploy(a platform.Args, s *App) (any, error) {
	return s.deploy(a.At(1), platform.Fallback(a.Get("mux"), "rex"))
}
