package checks

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	b, e := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if e != nil {
		t.Fatalf("git %s: %s %v", strings.Join(args, " "), b, e)
	}
	return strings.TrimSpace(string(b))
}

func TestGoTestScopesToTheModuleRoot(t *testing.T) {
	raw := t.TempDir()
	root, e := filepath.EvalSymlinks(raw)
	must(t, e)
	module := filepath.Join(root, "go", "mission")
	must(t, os.MkdirAll(module, 0o755))
	must(t, os.WriteFile(filepath.Join(module, "go.mod"), []byte("module example.test/x\n\ngo 1.26.0\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(module, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644))
	must(t, os.Symlink(module, filepath.Join(root, "linked-skill")))
	git(t, root, "init", "-b", "main")
	git(t, root, "add", "-A")

	got, e := moduleRoot(root)
	must(t, e)
	if got != module {
		t.Fatalf("moduleRoot = %q, want %q", got, module)
	}
	first, e := repositoryHash(root)
	must(t, e)
	if first == "" {
		t.Fatal("empty module fingerprint")
	}
	must(t, os.WriteFile(filepath.Join(module, "extra.go"), []byte("package main\n"), 0o644))
	git(t, root, "add", "-A")
	second, e := repositoryHash(root)
	must(t, e)
	if second == first {
		t.Fatal("a new module file must change the fingerprint")
	}
	must(t, os.WriteFile(filepath.Join(root, "README.md"), []byte("outside the module\n"), 0o644))
	git(t, root, "add", "-A")
	third, e := repositoryHash(root)
	must(t, e)
	if third != second {
		t.Fatal("a file outside the module must not change the fingerprint")
	}
}

func TestFingerprintCarriesTheArtifactAndTheCheckout(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	must(t, e)
	must(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/x\n\ngo 1.26.0\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644))
	git(t, root, "init", "-b", "main")
	git(t, root, "add", "-A")

	a := mission.Attempt{ID: "attempt-1", Cwd: root}
	st := mission.Step{Checks: []string{"go-test"}}
	snap := mission.Snapshot{Artifact: []byte("done"), ArtifactHash: mission.Digest([]byte("done"))}
	first, e := New().Fingerprint(a, st, snap)
	must(t, e)
	if first.RepoErr != nil {
		t.Fatalf("a clean checkout failed to fingerprint: %v", first.RepoErr)
	}
	if first.Hash == "" || first.ArtifactHash != snap.ArtifactHash || string(first.Artifact) != "done" {
		t.Fatalf("fingerprint dropped the caller's snapshot: %+v", first)
	}
	must(t, os.WriteFile(filepath.Join(root, "extra.go"), []byte("package main\n"), 0o644))
	git(t, root, "add", "-A")
	second, e := New().Fingerprint(a, st, snap)
	must(t, e)
	if second.Hash == first.Hash {
		t.Fatal("a changed checkout did not move the fingerprint")
	}
	plain, e := New().Fingerprint(mission.Attempt{ID: "attempt-1", Cwd: t.TempDir()}, mission.Step{}, snap)
	must(t, e)
	if plain.RepoErr != nil || plain.Hash == "" {
		t.Fatalf("a result-only step read the checkout: %+v", plain)
	}
}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func TestCappedOutputKeepsOneMiB(t *testing.T) {
	var out cappedOutput
	n, e := io.Copy(&out, bytes.NewReader(bytes.Repeat([]byte("x"), 3<<20)))
	must(t, e)
	_, e = out.Write([]byte("last output\n"))
	must(t, e)
	if n != 3<<20 || len(out.Bytes()) != 1<<20 || !out.truncated || !bytes.HasSuffix(out.Bytes(), []byte("last output\n")) {
		t.Fatalf("copied %d, kept %d bytes, truncated %v; expected tail output", n, len(out.Bytes()), out.truncated)
	}
}

func TestMissingToolIsInconclusiveAndNamed(t *testing.T) {
	res, _, e := New().Run("cmd:true && no-such-tool-xyz --version", t.TempDir(), mission.Snapshot{})
	if e != nil {
		t.Fatal(e)
	}
	if res.Verdict != "inconclusive" || !strings.Contains(res.Summary, "no-such-tool-xyz not found") {
		t.Fatalf("missing tool: %+v", res)
	}
}

func TestLeftoverProcessesAreStoppedAndDoNotChangeTheVerdict(t *testing.T) {
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "sleep.pid")
	res, log, e := New().Run("cmd:sleep 30 & echo $! > "+pidfile+"; exit 0", dir, mission.Snapshot{})
	if e != nil || res.Verdict != "passed" || !strings.Contains(res.Summary, "stopped processes it left running") {
		t.Fatalf("a check that exits 0 passes: %+v %v", res, e)
	}
	if !strings.Contains(string(log), "left processes running") {
		t.Fatalf("the log notes the leftover processes: %s", log)
	}
	b, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil && !zombie(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("the detached sleep %d is still running", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
	res, _, _ = New().Run("cmd:sleep 30 & exit 3", dir, mission.Snapshot{})
	if res.Verdict != "failed" || !strings.Contains(res.Summary, "exited 3") {
		t.Fatalf("a failing exit still fails with leftovers: %+v", res)
	}
}

func zombie(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	fields := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	return len(fields) > 0 && fields[0] == "Z"
}
