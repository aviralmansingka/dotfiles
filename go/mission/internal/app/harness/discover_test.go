package harness

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDiscoverSessionToleratesACoarseFileClock(t *testing.T) {
	cwd := t.TempDir()
	dir := t.TempDir()
	h := Harness{Transcript: filepath.Join(dir, "rollout-*-{session}.jsonl")}
	write := func(id string, age time.Duration, launched time.Time) string {
		file := filepath.Join(dir, "rollout-x-"+id+".jsonl")
		if err := os.WriteFile(file, []byte(`{"type":"session_meta","payload":{"id":"`+id+`","cwd":"`+cwd+`"}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		at := launched.Add(-age)
		if err := os.Chtimes(file, at, at); err != nil {
			t.Fatal(err)
		}
		return file
	}
	launched := time.Now()
	old := write("old", time.Minute, launched)
	if id, _ := h.DiscoverSession(cwd, launched); id != "" {
		t.Fatalf("a rollout from a minute before launch was taken: %s", id)
	}
	os.Remove(old)
	file := write("fresh", 5*time.Millisecond, launched)
	if id, got := h.DiscoverSession(cwd, launched); id != "fresh" || got != file {
		t.Fatalf("a rollout stamped just before launch by a coarse clock was missed: %q %q", id, got)
	}
}

func TestDiscoverSessionSkipsTheReviewerCodexSpawns(t *testing.T) {
	cwd, dir, launched := t.TempDir(), t.TempDir(), time.Now()
	h := Harness{Transcript: filepath.Join(dir, "rollout-*-{session}.jsonl")}
	for name, meta := range map[string]string{
		"rollout-1-main.jsonl":     `{"session_id":"main","id":"main","source":"exec","thread_source":"user","cwd":"` + cwd + `"}`,
		"rollout-2-reviewer.jsonl": `{"session_id":"main","id":"reviewer","parent_thread_id":"main","source":{"subagent":{"other":"guardian"}},"thread_source":"guardian_review","cwd":"` + cwd + `"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"type":"session_meta","payload":`+meta+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if id, _ := h.DiscoverSession(cwd, launched); id != "main" {
		t.Fatalf("the reviewer's rollout was taken for the trooper's: %q", id)
	}
}
