package pisession

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func sessionFile(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "session.jsonl")
	b := []byte{}
	for _, line := range lines {
		b = append(b, []byte(line+"\n")...)
	}
	if e := os.WriteFile(p, b, 0o600); e != nil {
		t.Fatal(e)
	}
	return p
}

func TestHeaderReadsTheFirstLine(t *testing.T) {
	p := sessionFile(t, `{"type":"session","id":"pi-1","cwd":"/work/tree"}`, `{"type":"message"}`)
	h, e := Header(p)
	if e != nil {
		t.Fatal(e)
	}
	if h.HeaderErr != nil || h.Type != "session" || h.ID != "pi-1" || h.Cwd != "/work/tree" {
		t.Fatalf("header = %+v", h)
	}
}

func TestHeaderReportsWhyThereIsNoIdentity(t *testing.T) {
	h, e := Header(sessionFile(t))
	if e != nil {
		t.Fatal(e)
	}
	if !errors.Is(h.HeaderErr, io.EOF) {
		t.Fatalf("empty file HeaderErr = %v, want io.EOF", h.HeaderErr)
	}
	h, e = Header(sessionFile(t, "not json"))
	if e != nil {
		t.Fatal(e)
	}
	if h.HeaderErr == nil || errors.Is(h.HeaderErr, io.EOF) {
		t.Fatalf("undecodable header HeaderErr = %v, want a decode error", h.HeaderErr)
	}
	h, e = Header(sessionFile(t, `{"type":"message","id":"pi-1"}`))
	if e != nil {
		t.Fatal(e)
	}
	if h.HeaderErr != nil || h.Type != "message" {
		t.Fatalf("header = %+v", h)
	}
}

func TestHeaderReportsAnUnreadableFile(t *testing.T) {
	_, e := Header(filepath.Join(t.TempDir(), "missing.jsonl"))
	if e == nil {
		t.Fatal("a missing session file read as a header")
	}
	if _, ok := e.(*mission.DomainError); ok {
		t.Fatalf("a read failure became a domain refusal: %v", e)
	}
}
