package dispatch

import (
	"time"

	"mission.local/prototype/internal/ports/bus"
)

const wakeTTL = 10 * time.Second

type cached[T any] struct {
	value T
	found bool
	at    time.Time
}

type turf struct{ *Dispatcher }

func (d turf) claims(j bus.DispatchJob) bool {
	d.mu.Lock()
	busy := d.busy[j.ID]
	d.mu.Unlock()
	if busy || !d.cfg.Claims(j.Actor) {
		return false
	}
	if d.Crew == nil {
		return !d.cfg.HomedOnly
	}
	if IsCrew(j.Actor) {
		w, found := d.crew(j.Actor, false)
		return found && d.here(w.Machine)
	}
	home, known := d.home(j.Channel)
	return known && d.here(home)
}

func (d turf) here(home string) bool {
	return home == d.Crew.Machine() || home == "" && !d.cfg.HomedOnly
}

func (d turf) home(channel string) (string, bool) {
	d.mu.Lock()
	c, ok := d.homes[channel]
	d.mu.Unlock()
	if ok && time.Since(c.at) < wakeTTL {
		return c.value, true
	}
	home, err := d.Crew.Home(channel)
	if err != nil {
		d.logf("%s: home: %v", channel, err)
		return "", false
	}
	d.mu.Lock()
	d.homes[channel] = cached[string]{value: home, found: true, at: time.Now()}
	d.mu.Unlock()
	return home, true
}

func (d turf) crew(actor string, fresh bool) (Wake, bool) {
	d.mu.Lock()
	c, ok := d.wakes[actor]
	d.mu.Unlock()
	if ok && !fresh && time.Since(c.at) < wakeTTL {
		return c.value, c.found
	}
	w, found, err := d.Crew.Latest(actor)
	if err != nil {
		d.logf("%s: ledger: %v", actor, err)
		return Wake{}, false
	}
	d.mu.Lock()
	d.wakes[actor] = cached[Wake]{value: w, found: found, at: time.Now()}
	d.mu.Unlock()
	return w, found
}
