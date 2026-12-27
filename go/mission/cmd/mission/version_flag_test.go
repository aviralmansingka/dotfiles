package main

import (
	"strings"
	"testing"
)

func TestVersionFlagPrintsCommit(t *testing.T) {
	rev, at := buildRevision, buildTime
	t.Cleanup(func() { buildRevision, buildTime = rev, at })
	buildRevision, buildTime = "deadbeefcafe", "2026-11-05T19:00:00+00:00"
	out := captureStdout(t, func() { execute([]string{"--version"}) })
	if !strings.Contains(out, "rev deadbeefcafe") || strings.Contains(out, "mission --version") {
		t.Fatalf("--version = %q", out)
	}
}
