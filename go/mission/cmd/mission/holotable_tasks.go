package main

import (
	"context"
	"time"

	"mission.local/prototype/internal/app/tasks"
	"mission.local/prototype/internal/ui/holotable"
)

type storeBeats struct{ store missionBus }

func (b storeBeats) Beat(run string, at time.Time) error {
	return b.store.Beat(context.Background(), run, at)
}

func (b storeBeats) LastBeat(run string) (time.Time, bool, error) {
	return b.store.LastBeat(context.Background(), run)
}

func holotableTasks(vault string, store missionBus) holotable.Option {
	st, err := storeOn(vault, store)
	if err != nil {
		return holotable.WithoutTasks("missions are unavailable: " + err.Error())
	}
	s := newApp(st, "mission holotable")
	s.Beats = storeBeats{store}
	return holotable.WithTasks(holotable.LedgerTasks{Source: &tasks.Source{Views: s.views(), Bus: store}})
}
