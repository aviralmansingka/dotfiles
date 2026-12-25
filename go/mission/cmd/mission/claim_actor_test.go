package main

import "testing"

func TestClaimedCrewCanBeTagged(t *testing.T) {
	t.Parallel()
	const byFlag, byEnv, named = "trooper-by-flag-1", "trooper-by-env-1", "trooper-named-1"
	attach := []string{"attach", "--harness", "claude", "--session-id", "session-1"}
	for name, c := range map[string]struct {
		argv     []string
		as, env  string
		recorded string
	}{
		"claim --as":           {argv: []string{"claim"}, as: byFlag, recorded: byFlag},
		"claim MISSION_ACTOR":  {argv: []string{"claim"}, env: byEnv, recorded: byEnv},
		"claim --as over env":  {argv: []string{"claim"}, as: byFlag, env: byEnv, recorded: byFlag},
		"claim --agent wins":   {argv: []string{"claim", "--agent", named}, as: byFlag, recorded: named},
		"attach --as":          {argv: attach, as: byFlag, recorded: byFlag},
		"attach MISSION_ACTOR": {argv: attach, env: byEnv, recorded: byEnv},
		"attach --agent wins":  {argv: append(attach[:len(attach):len(attach)], "--agent", named), as: byFlag, recorded: named},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newLedgerCLI(t, 1, false)
			f.setenv("MISSION_ACTOR", c.env)
			argv := append([]string{c.argv[0], f.handle, "S01"}, c.argv[1:]...)
			if c.as != "" {
				argv = append(argv, "--as", c.as)
			}
			if r, code := f.exec(argv...); code != 0 {
				t.Fatalf("mission %v: %+v", argv, r.Error)
			}
			if got := f.record().State.Attempts[0].Agent; got != c.recorded {
				t.Fatalf("recorded holder = %q, want %q", got, c.recorded)
			}
			f.ok("", "post", "m/"+f.handle, "@"+c.recorded+" status?")
		})
	}
}
