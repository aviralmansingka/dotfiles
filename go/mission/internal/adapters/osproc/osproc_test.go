package osproc

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/proc"
)

func TestWaitReportsTheExitCode(t *testing.T) {
	var out bytes.Buffer
	p, err := Starter{}.Start(context.Background(), proc.Spec{Argv: []string{"sh", "-c", "echo out; echo err >&2; exit 3"}, Stdout: &out, Stderr: &out})
	if err != nil {
		t.Fatal(err)
	}
	if code := proc.ExitCode(p.Wait()); code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
	if out.String() != "out\nerr\n" {
		t.Fatalf("combined output = %q", out.String())
	}
}

func TestSignalReachesTheWholeOwnGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	p, err := Starter{}.Start(context.Background(), proc.Spec{Argv: []string{"sh", "-c", "sleep 30 & echo $! > " + pidFile + ".tmp; mv " + pidFile + ".tmp " + pidFile + "; wait"}, OwnGroup: true})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	pid, _ := os.ReadFile(pidFile)
	for len(pid) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		pid, _ = os.ReadFile(pidFile)
	}
	if len(pid) == 0 {
		t.Fatal("the group never started its background sleep")
	}
	if err := p.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if code := proc.ExitCode(p.Wait()); code != -1 {
		t.Fatalf("exit code = %d, want -1 for a signaled process", code)
	}
	stat := "/proc/" + strings.TrimSpace(string(pid)) + "/stat"
	for {
		b, err := os.ReadFile(stat)
		if err != nil || strings.Contains(string(b), ") Z ") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the background sleep outlived SIGKILL to its group: %s", b)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPathOverridesTheLookup(t *testing.T) {
	var out bytes.Buffer
	p, err := Starter{}.Start(context.Background(), proc.Spec{Path: "/bin/sh", Argv: []string{"no-such-runner", "-c", "echo $0"}, Stdout: &out})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "no-such-runner\n" {
		t.Fatalf("argv[0] = %q, want the spec's", out.String())
	}
}
