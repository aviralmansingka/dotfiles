package ledger

import (
	"strings"
	"testing"
)

func TestSeatsKeepARemoteBusURLAsIs(t *testing.T) {
	for _, loc := range []string{"https://bus.example", "postgres://u@db.example/mission"} {
		t.Setenv("MISSION_BUS", loc)
		env := StateEnv(t.TempDir())
		if !strings.Contains(strings.Join(env, "\n"), "MISSION_BUS="+loc) {
			t.Errorf("StateEnv() = %v, want MISSION_BUS=%s", env, loc)
		}
	}
}
