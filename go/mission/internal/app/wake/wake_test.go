package wake

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWakeCoalescesAndKeepsAPersonWake(t *testing.T) {
	log := filepath.Join(t.TempDir(), "wakes")
	w := &Waker{Run: func(kind string) ([]byte, error) {
		return exec.Command("sh", "-c", `sleep 0.2; echo "$1" >> `+log, "wake", kind).CombinedOutput()
	}}
	w.Wake("aviral/captain")
	time.Sleep(50 * time.Millisecond)
	w.Wake("aviral/captain")
	w.Wake("aviral")
	w.Wake("aviral/scout")
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, _ := os.ReadFile(log)
		got := strings.Fields(string(data))
		if len(got) == 2 {
			if got[0] != "agent" || got[1] != "person" {
				t.Fatalf("wakes = %q", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("wakes = %q", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	if data, _ := os.ReadFile(log); len(strings.Fields(string(data))) != 2 {
		t.Fatalf("extra wakes: %q", data)
	}
}
