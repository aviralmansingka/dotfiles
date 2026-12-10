package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mission.local/prototype/internal/platform"
)

func TestLaunchRequestIsWrittenOnce(t *testing.T) {
	dir, handle := t.TempDir(), "dotfiles/test-mission"
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l, created, e := requestLaunch(dir, launchOwner{}, handle, "dotfiles", at)
	must(t, e)
	if !created || l.State != launchPending {
		t.Fatalf("first request: created=%v state=%s", created, l.State)
	}
	again, created, e := requestLaunch(dir, launchOwner{}, handle, "dotfiles", at.Add(time.Minute))
	must(t, e)
	if created || again.Requested != l.Requested {
		t.Fatal("a live request was rewritten")
	}
	must(t, platform.AtomicWrite(launchFile(dir, handle), []byte(`{"handle":"`+handle+`","repo":"dotfiles","requested_at":"2026-01-01T00:00:00Z","state":"claimed"}`)))
	if _, created, e = requestLaunch(dir, launchOwner{}, handle, "dotfiles", at); e != nil || created {
		t.Fatalf("claimed request: created=%v err=%v", created, e)
	}
}

func TestFailedLaunchCanBeRequestedAgain(t *testing.T) {
	dir, handle := t.TempDir(), "dotfiles/test-mission"
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	_, _, e := requestLaunch(dir, launchOwner{}, handle, "dotfiles", at)
	must(t, e)
	must(t, platform.AtomicWrite(launchFile(dir, handle), []byte(`{"handle":"`+handle+`","repo":"dotfiles","state":"failed","error":"Rex is not running"}`)))
	if _, created, e := requestLaunch(dir, launchOwner{}, handle, "dotfiles", at.Add(time.Minute)); e != nil || !created {
		t.Fatalf("a failed request must be retryable: created=%v err=%v", created, e)
	}
}

func TestLaunchReadIgnoresTornFiles(t *testing.T) {
	dir, handle := t.TempDir(), "dotfiles/test-mission"
	must(t, os.MkdirAll(filepath.Dir(launchFile(dir, handle)), 0700))
	must(t, os.WriteFile(launchFile(dir, handle), []byte(`{"handle":`), 0600))
	if _, ok := readLaunch(dir, handle); ok {
		t.Fatal("a torn request is not a request")
	}
	if len(launches(dir)) != 0 {
		t.Fatal("a torn request must not reach the list")
	}
}

func TestLaunchFilesAreNamedPerHandle(t *testing.T) {
	if got := filepath.Base(launchFile(t.TempDir(), "dotfiles/missions-desk-ui")); got != "dotfiles--missions-desk-ui.json" {
		t.Fatalf("file = %s", got)
	}
}
