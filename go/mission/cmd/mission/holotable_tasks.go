package main

import (
	"context"
	"time"

	"mission.local/prototype/internal/adapters/vaultfs"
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
	ok, err := vaultfs.HasMissions(vault)
	switch {
	case err != nil:
		return holotable.WithoutTasks("no missions ledger on this machine: " + err.Error())
	case !ok:
		return holotable.WithoutTasks("no missions ledger on this machine (" + vault + "/6_missions)")
	}
	s, err := loadApp(vault, "mission holotable")
	if err != nil {
		return holotable.WithoutTasks("no missions ledger on this machine: " + err.Error())
	}
	s.Beats = storeBeats{store}
	return holotable.WithTasks(holotable.LedgerTasks{Source: &tasks.Source{Views: s.views(), Bus: store}})
}
