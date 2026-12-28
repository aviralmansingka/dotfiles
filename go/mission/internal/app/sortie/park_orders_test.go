package sortie

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestCaptainOrdersTeachParking(t *testing.T) {
	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	orders := CaptainOrders(r)
	for _, want := range []string{
		"Before the first step, and before each later one, check whether the brief or the step says to wait for something that is not there yet",
		"mission park " + h + " --on TARGET --note TEXT",
		"Do not poll or sleep",
		"Do not park for something only the general can do",
		"If a trooper reports `blocked` on other work, park the mission",
		"Do not fail the step, which spends an attempt",
		"When woken, read what happened",
		"bring the new main into the mission branch",
		"After bad news, decide whether the mission can still go on, and ask the general if not",
	} {
		if !strings.Contains(orders, want) {
			t.Errorf("orders miss %q:\n%s", want, orders)
		}
	}
}

func TestCaptainOrdersOfAParkedMissionWait(t *testing.T) {
	s, h := fixture(t)
	_, e := s.Update(h, func(r *mission.Record) error {
		r.State.Status = mission.StatusParked
		r.State.Parked = &mission.Park{Target: "dotfiles/target", Note: "wait for the merge", Actor: "general", At: mission.Now()}
		return nil
	})
	must(t, e)
	r, e := s.Load(h)
	must(t, e)
	orders := CaptainOrders(r)
	for _, want := range []string{"## Parked", "parked until dotfiles/target settles", "Start nothing", "End your turn"} {
		if !strings.Contains(orders, want) {
			t.Errorf("parked orders miss %q:\n%s", want, orders)
		}
	}
}
