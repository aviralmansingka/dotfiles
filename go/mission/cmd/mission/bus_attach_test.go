package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

type attachmentEnvelope struct {
	OK   bool `json:"ok"`
	Data struct {
		Attachment bus.Attachment `json:"attachment"`
		Path       string         `json:"path"`
	} `json:"data"`
}

func TestBusAttachments(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "bus.db")
	t.Setenv("MISSION_BUS", db)
	t.Setenv("MISSION_ACTOR", "")
	shot, log := filepath.Join(dir, "after.png"), filepath.Join(dir, "run.log")
	must(t, os.WriteFile(shot, []byte("\x89PNG\r\n\x1a\nfake image"), 0o644))
	must(t, os.WriteFile(log, []byte("ok 1\nok 2\n"), 0o644))

	posted := busOK(t, "ana", "post", "c", "fixed, see after", "--attach", shot, "--attach", log, "--idempotency-key", "k").Data.Message
	if len(posted.Attachments) != 2 {
		t.Fatalf("posted attachments = %+v", posted.Attachments)
	}
	read := busOK(t, "ana", "read", "c").Data.Messages
	if len(read) != 1 || len(read[0].Attachments) != 2 {
		t.Fatalf("read = %+v", read)
	}
	for i, path := range []string{shot, log} {
		a := read[0].Attachments[i]
		want, _ := os.ReadFile(path)
		if a.Name != filepath.Base(path) || a.Size != int64(len(want)) {
			t.Fatalf("attachment %d = %+v", i, a)
		}
		for _, ref := range []string{strconv.FormatInt(a.ID, 10), a.SHA256} {
			out := filepath.Join(dir, "copy-"+ref[:1]+a.Name)
			var env attachmentEnvelope
			raw := captureStdout(t, func() { execute([]string{"attachment", "get", ref, "--output", out}) })
			must(t, json.Unmarshal([]byte(raw), &env))
			got, err := os.ReadFile(out)
			if !env.OK || env.Data.Path != out || env.Data.Attachment != a || err != nil || !bytes.Equal(got, want) {
				t.Fatalf("attachment get %s = %s; bytes %q, %v", ref, raw, got, err)
			}
		}
		var env attachmentEnvelope
		must(t, json.Unmarshal([]byte(captureStdout(t, func() { execute([]string{"attachment", "get", a.SHA256}) })), &env))
		if stored, _ := os.ReadFile(env.Data.Path); env.Data.Path != filepath.Join(db+".files", a.SHA256) || !bytes.Equal(stored, want) {
			t.Fatalf("stored path = %q", env.Data.Path)
		}
	}

	dup := busOK(t, "ana", "post", "c", "fixed, see after", "--attach", shot, "--attach", log, "--idempotency-key", "k")
	if !dup.Data.Duplicate || dup.Data.Message.ID != posted.ID {
		t.Fatalf("repeat = %+v", dup.Data)
	}
	if env := busRun(t, "ana", "post", "c", "fixed, see after", "--attach", shot, "--idempotency-key", "k"); env.OK || env.Error.Code != "idempotency_conflict" {
		t.Fatalf("changed attachments = %+v", env.Error)
	}

	big := filepath.Join(dir, "big.bin")
	must(t, os.WriteFile(big, nil, 0o644))
	must(t, os.Truncate(big, bus.MaxAttachmentSize+1))
	if env := busRun(t, "ana", "post", "c", "too big", "--attach", big); env.OK || env.Error.Code != "too_large" {
		t.Fatalf("oversized = %+v", env.Error)
	}
	if env := busRun(t, "ana", "attachment", "get", "99"); env.OK || env.Error.Code != "not_found" {
		t.Fatalf("missing attachment = %+v", env.Error)
	}
	if n := len(busOK(t, "ana", "read", "c").Data.Messages); n != 1 {
		t.Fatalf("messages = %d, want 1", n)
	}
}
