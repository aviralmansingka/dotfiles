package main

import (
	"strings"

	"mission.local/prototype/internal/app/define"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/domain/mission"
)

func cmdFix(a Args, s *app) (any, error) {
	h, text := a.At(1), strings.TrimSpace(a.Get("text"))
	if h == "" || text == "" || len(a.Pos) > 2 {
		return nil, mission.Problem("usage", "fix needs a mission and what to fix: mission fix REPO/SLUG --text TEXT")
	}
	return define.Fixes{Definer: s.definer()}.Fix(h, text, busProfile(a))
}

func cmdChecked(a Args, s *app) (any, error) {
	h := a.At(1)
	if h == "" || a.Get("note") == "" || len(a.Pos) > 2 {
		return nil, mission.Problem("usage", "checked needs a mission and what the check found: mission checked REPO/SLUG --note TEXT")
	}
	return sortie.Checkups{Recovery: sortie.Recovery{Sorties: s.sorties()}}.Checked(h, a.Get("note"), busProfile(a))
}
