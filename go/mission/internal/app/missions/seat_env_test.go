package missions

import (
	"strings"
	"testing"
)

func TestSeatsKeepARemoteBusURLAsIs(t *testing.T) {
	for _, loc := range []string{"https://bus.example", "postgres://u@db.example/mission"} {
		t.Setenv("MISSION_BUS", loc)
		s, _ := fixture(t)
		env := s.stateEnv()
		if !strings.Contains(strings.Join(env, "\n"), "MISSION_BUS="+loc) {
			t.Errorf("stateEnv() = %v, want MISSION_BUS=%s", env, loc)
		}
	}
}
