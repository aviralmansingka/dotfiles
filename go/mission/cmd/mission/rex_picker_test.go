package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestRexPickerStartsReadyMission(t *testing.T) {
	if _, e := exec.LookPath("jq"); e != nil {
		t.Skip("jq is not on PATH")
	}
	lua := readRepoFile(t, "rex/.config/rex/missions.lua")
	picker := regexp.MustCompile(`(?s)local picker = \[\[(.*?)\]\]`).FindStringSubmatch(lua)
	if len(picker) != 2 || !strings.Contains(lua, `{ "sh", "-lc", picker }`) {
		t.Fatal("Rex action does not run the picker")
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "mission.log")
	t.Setenv("CALLS", log)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	must(t, os.WriteFile(filepath.Join(bin, "mission"), []byte(`#!/bin/sh
printf '%s\n' "$*" >> "$CALLS"
case "$*" in
  'list --json') printf '%s\n' '{"ok":true,"data":[{"handle":"demo/finished","mission":{"title":"Finished"},"state":{"status":"succeeded"}},{"handle":"demo/ready","mission":{"title":"Ready"},"state":{"status":"ready"}}]}' ;;
  'start demo/ready') ;;
  *) exit 7 ;;
esac
`), 0700))
	must(t, os.WriteFile(filepath.Join(bin, "fzf"), []byte("#!/bin/sh\nhead -n 1\n"), 0700))
	if out, e := exec.Command("sh", "-c", picker[1]).CombinedOutput(); e != nil {
		t.Errorf("picker: %v: %s", e, out)
	}
	calls, e := os.ReadFile(log)
	must(t, e)
	if string(calls) != "list --json\nstart demo/ready\n" {
		t.Fatalf("picker called:\n%s", calls)
	}
}
