package holotable

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"mission.local/prototype/internal/ports/bus"
)

func OpenTestBoard(t *testing.T, store bus.Store, src BoardSource, clock func() time.Time) *Model {
	old := now
	now = clock
	t.Cleanup(func() { now = old })
	m := open(t, store, DemoUser, 180, 55, WithBoard(src))
	press(m, "gb")
	return m
}

func (m *Model) BoardTick() {
	m.tick = func(_ time.Duration, f func(time.Time) tea.Msg) tea.Cmd {
		return func() tea.Msg { return f(now()) }
	}
	m.ticking = false
	m.Update(m.startTick()())
}

var PressBoard = press
var BoardIDs = rowIDs
