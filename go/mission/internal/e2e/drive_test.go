package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/rivo/uniseg"
)

const tapes = "../../tapes/drive"

var holoDrive, _ = filepath.Abs("../../../../scripts/holo-drive")

func TestDrive(t *testing.T) {
	if os.Getenv("MISSION_E2E") != "1" {
		t.Skip("set MISSION_E2E=1 (scripts/verify-missions ui) to drive the real binary through tmux")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed; the drive scenarios need it")
	}
	bin := filepath.Join(t.TempDir(), "mission")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/mission").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	outRoot := os.Getenv("HOLO_DRIVE_OUT")
	if outRoot == "" {
		outRoot = t.TempDir()
	}

	scripts, _ := filepath.Glob(filepath.Join(tapes, "*.drive"))
	if len(scripts) < 3 {
		t.Fatalf("want at least 3 drive scenarios in %s, got %v", tapes, scripts)
	}
	for _, script := range scripts {
		name := strings.TrimSuffix(filepath.Base(script), ".drive")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(outRoot, name)
			out, err := drive(t, bin, script, dir)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			captures, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
			if len(captures) == 0 {
				t.Fatalf("%s captured nothing", name)
			}
			for _, c := range captures {
				if strings.Contains(filepath.Base(c), "help") { // the overlay covers the boxes under it
					continue
				}
				screen, err := os.ReadFile(c)
				if err != nil {
					t.Fatal(err)
				}
				for _, b := range borderBreaks(string(screen)) {
					t.Errorf("%s: %s", filepath.Base(c), b)
				}
			}
		})
	}

	t.Run("broken expectation", func(t *testing.T) {
		t.Parallel()
		script := writeScript(t, `size 80x24
run mission post general "hello from the broken drive"
start holotable
wait /Message #general/
expect /this text is not on screen/
`)
		out, err := drive(t, bin, script, t.TempDir())
		if err == nil {
			t.Fatalf("broken drive passed:\n%s", out)
		}
		for _, want := range []string{
			filepath.Base(script) + ":5: expect /this text is not on screen/",
			"FAIL: screen does not match /this text is not on screen/",
			"--- screen (80x24) ---",
			"hello from the broken drive",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("failure output lacks %q:\n%s", want, out)
			}
		}
	})

	t.Run("mouse", func(t *testing.T) {
		t.Parallel()
		script := writeScript(t, `size 80x10
start -v
click 3 4
wheel up 10 2
wheel down 1 1
key Enter
wait /\^\[\[<0;3;4M\^\[\[<0;3;4m\^\[\[<64;10;2M\^\[\[<65;1;1M/
`)
		cat, err := exec.LookPath("cat")
		if err != nil {
			t.Skip("no cat")
		}
		if out, err := drive(t, cat, script, t.TempDir()); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	})
}

func TestBorderBreaks(t *testing.T) {
	whole := "╭──╮╭─╮\n│ab││c│\n├──┤╰─╯\n╰──╯ x \n"
	if b := borderBreaks(whole); len(b) != 0 {
		t.Fatalf("an aligned screen breaks: %v", b)
	}
	shifted := "╭───╮\n│ x│\n╰───╯\n"
	if b := borderBreaks(shifted); len(b) == 0 {
		t.Fatal("a border one column off passes")
	}
}

// borderBreaks lists each vertical box edge that does not meet another
// edge or a horizontal rule in the row above or below, in tmux's columns.
func borderBreaks(screen string) []string {
	const up, down = "│┤├╯╰┼┴", "│┤├╮╭┼┬"
	var grid []map[int]rune
	for _, row := range strings.Split(strings.TrimRight(screen, "\n"), "\n") {
		cells, col := map[int]rune{}, 0
		for _, r := range row {
			cells[col] = r
			col += uniseg.StringWidth(string(r))
		}
		grid = append(grid, cells)
	}
	meets := func(r rune, set string) bool { return r == '─' || strings.ContainsRune(set, r) }
	var out []string
	for i, cells := range grid {
		for col, r := range cells {
			if i > 0 && strings.ContainsRune(up, r) && !meets(grid[i-1][col], down) {
				out = append(out, fmt.Sprintf("row %d column %d: %c has %q above", i, col, r, grid[i-1][col]))
			}
			if i+1 < len(grid) && strings.ContainsRune(down, r) && !meets(grid[i+1][col], up) {
				out = append(out, fmt.Sprintf("row %d column %d: %c has %q below", i, col, r, grid[i+1][col]))
			}
		}
	}
	return out
}

func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probe.drive")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func drive(t *testing.T, bin, script, out string) (string, error) {
	t.Helper()
	tmp := t.TempDir()
	cmd := exec.Command(holoDrive, "-o", out, script)
	cmd.Env = append(os.Environ(), "MISSION_BIN="+bin, "TMPDIR="+tmp)
	output, err := cmd.CombinedOutput()

	if left, _ := os.ReadDir(tmp); len(left) > 0 {
		t.Errorf("drive left %d entries in its TMPDIR, first %s", len(left), left[0].Name())
	}
	for _, pid := range processesWithEnv(tmp) {
		t.Errorf("process %d outlived the drive: %s", pid, cmdline(pid))
		syscall.Kill(pid, syscall.SIGKILL)
	}
	return string(output), err
}

func processesWithEnv(needle string) []int {
	var pids []int
	dirs, _ := os.ReadDir("/proc")
	for _, d := range dirs {
		var pid int
		if _, err := fmt.Sscan(d.Name(), &pid); err != nil || pid == os.Getpid() {
			continue
		}
		env, err := os.ReadFile(filepath.Join("/proc", d.Name(), "environ"))
		if err == nil && strings.Contains(string(env), needle) {
			pids = append(pids, pid)
		}
	}
	return pids
}

func cmdline(pid int) string {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return strings.ReplaceAll(string(b), "\x00", " ")
}
