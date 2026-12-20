package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestAdvisoryPrefixAcceptedByDefine(t *testing.T) {
	s, h := fixture(t)
	for name, ok := range map[string]bool{"advisory:cmd:vhs tapes/x.tape": true, "advisory:go-test": true, "advisory:": false, "advisory:bogus": false, "advisory:advisory:go-test": false} {
		if mission.KnownCheck(name) != ok {
			t.Fatalf("KnownCheck(%q) != %v", name, ok)
		}
	}
	brief := filepath.Join(t.TempDir(), "brief.md")
	must(t, os.WriteFile(brief, []byte("---\ntitle: Tapes\ngoal: Record tapes\nkind: research\nsteps:\n  - title: Tape\n    checks:\n      - advisory:cmd:vhs tapes/x.tape\n---\nBody\n"), 0600))
	for _, handle := range []string{"dotfiles/tapes", h} {
		if _, e := cli(t, s, "define", handle, "--file", brief); e != nil {
			t.Fatalf("%s: %v", handle, e)
		}
		r, e := s.ledger().Load(handle)
		must(t, e)
		if got := mission.StepChecks(r.Mission.Steps[0]); got[1] != "advisory:cmd:vhs tapes/x.tape" {
			t.Fatalf("%s checks: %v", handle, got)
		}
	}
}

func TestHelpListsCompleteAndClaims(t *testing.T) {
	for _, want := range []string{"mission complete STEP --brief FILE [--evidence REF]...", "--take", "advisory:"} {
		if !strings.Contains(help, want) {
			t.Fatalf("help misses %q", want)
		}
	}
}
