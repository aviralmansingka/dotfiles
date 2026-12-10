package main

import (
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type incident struct {
	Run           mission.Attempt
	Cause         string
	Since         time.Time
	For           time.Duration
	Final         bool
	PostStuck     bool
	PostExhausted bool
}

func stuckRuns(r mission.Record, beats map[string]time.Time, now time.Time, posted map[string]bool) []incident {
	return nil
}

func (s *App) watch(h string, n int, now time.Time) error { return nil }
