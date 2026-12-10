package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const captainProfile = "../../../../pi/.pi/agent/extensions/interactive-subagents/agents/mission-captain.md"

func profileTools(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatalf("the captain profile is missing at %s: %v", path, e)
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

func TestCaptainProfileMatchesTheLoadout(t *testing.T) {
	profile := profileTools(t, captainProfile)
	if profile != captainLoadout {
		t.Fatalf("the captain profile and the launch allowlist disagree:\n  %s\n    tools: %s\n  captainLoadout\n    %s", captainProfile, profile, captainLoadout)
	}
	for _, banned := range []string{"edit", "write", "bash", "subagent", "subagent_message"} {
		for _, tool := range strings.Split(profile, ",") {
			if tool == banned {
				t.Fatalf("the captain profile grants %q: %s", banned, profile)
			}
		}
	}
	if want := []string{captainArgv()[0], "--tools", profile}; !reflect.DeepEqual(captainArgv(), want) {
		t.Fatalf("captain argv = %v, want %v", captainArgv(), want)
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
	argv := captainArgv()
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
