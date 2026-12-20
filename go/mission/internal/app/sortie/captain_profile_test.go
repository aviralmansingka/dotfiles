package sortie

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/osproc"
)

var hostApp = &Captains{Procs: osproc.Starter{}}

const missionProfiles = "../../../../../pi/.pi/agent/extensions/interactive-subagents/agents/"

func profileTools(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatalf("the profile is missing at %s: %v", path, e)
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		t.Fatalf("%s does not open with frontmatter", path)
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			break
		}
		value, ok := strings.CutPrefix(line, "tools:")
		if !ok {
			continue
		}
		var list []string
		for _, tool := range strings.Split(value, ",") {
			if tool = strings.TrimSpace(tool); tool != "" {
				list = append(list, tool)
			}
		}
		return strings.Join(list, ",")
	}
	t.Fatalf("%s declares no tools list", path)
	return ""
}

func checkLeadTools(t *testing.T, tools string) {
	t.Helper()
	list := strings.Split(tools, ",")
	for _, banned := range []string{"edit", "write", "subagent", "subagent_message", "subagents_list", "worktree"} {
		if slices.Contains(list, banned) {
			t.Fatalf("unexpected tool %q: %s", banned, tools)
		}
	}
	if want := "mission,read,grep,find,ls,bash,tool_search,ask_user_question"; tools != want {
		t.Fatalf("tools = %q, want %q", tools, want)
	}
}

func TestCaptainAndCommanderProfilesMatchTheLoadout(t *testing.T) {
	checkLeadTools(t, captainLoadout)
	for _, profile := range []string{"mission-captain.md", "mission-commander.md"} {
		t.Run(profile, func(t *testing.T) {
			checkLeadTools(t, profileTools(t, missionProfiles+profile))
		})
	}
	if want := []string{hostApp.captainArgv()[0], "--tools", captainLoadout}; !reflect.DeepEqual(hostApp.captainArgv(), want) {
		t.Fatalf("captain argv = %v, want %v", hostApp.captainArgv(), want)
	}
}

func TestCaptainArgvResolvesPiAbsolutely(t *testing.T) {
	bin := t.TempDir()
	abs := filepath.Join(bin, "pi")
	must(t, os.WriteFile(abs, []byte("#!/bin/sh\nexit 1\n"), 0700))
	t.Setenv("PATH", bin)
	path, e := exec.LookPath("pi")
	must(t, e)
	if path != abs {
		t.Fatalf("PATH did not resolve the fixture: %s", path)
	}
	argv := hostApp.captainArgv()
	if argv[0] != abs {
		t.Fatalf("captain argv[0] = %q, want the resolved binary %q", argv[0], abs)
	}
	if !strings.ContainsRune(argv[0], filepath.Separator) {
		t.Fatalf("captain argv[0] = %q: a window cannot resolve a bare name", argv[0])
	}
	if want := []string{"--tools", captainLoadout}; !reflect.DeepEqual(argv[1:], want) {
		t.Fatalf("captain flags = %v, want %v", argv[1:], want)
	}
}
