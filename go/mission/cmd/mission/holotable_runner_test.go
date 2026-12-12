package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHolotableRunner(t *testing.T) {
	dir := t.TempDir()
	fake := `#!/bin/sh
case "$1" in
  open) printf '{"data":{"action":"print","command":"inspect run"}}';;
  stop) printf '{"error":{"message":"already stopped"}}'; exit 1;;
  *) printf '%s:%s:%s:%s' "$MISSION_ACTOR" "$MISSION_VAULT" "$#" "$5";;
esac`
	if err := os.WriteFile(filepath.Join(dir, "mission"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("MISSION_VAULT", "wrong")
	t.Setenv("MISSION_ACTOR", "other")
	r := missionRunner{"chosen"}
	for actor, profile := range map[string]string{"me": "", "me/commander": "commander"} {
		out, err := r.Run(t.Context(), actor, "retry", "repo/slug", "S01", "--note", "redo; $HOME")
		if err != nil || out != profile+":chosen:5:redo; $HOME" {
			t.Fatalf("%q: %v", out, err)
		}
	}
	if out, err := r.Run(t.Context(), "me", "open", "repo/slug", "S01"); err != nil || out != "print inspect run" {
		t.Fatalf("%q: %v", out, err)
	}
	if _, err := r.Run(t.Context(), "me", "stop", "repo/slug"); err == nil || err.Error() != "already stopped" {
		t.Fatalf("got %v", err)
	}
}
