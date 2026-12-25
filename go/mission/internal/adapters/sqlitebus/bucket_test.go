package sqlitebus

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
)

type fakeBucket struct {
	held map[string][]byte
	down error
}

func (b *fakeBucket) Put(_ context.Context, sha string, data []byte) error {
	if b.down == nil {
		b.held[sha] = data
	}
	return b.down
}

func (b *fakeBucket) Get(_ context.Context, sha string) ([]byte, error) {
	data, ok := b.held[sha]
	if !ok {
		return nil, bus.ErrNotFound
	}
	return data, b.down
}

func (b *fakeBucket) Size(ctx context.Context, sha string) (int64, error) {
	data, err := b.Get(ctx, sha)
	return int64(len(data)), err
}

func (b *fakeBucket) Presign(method, sha string, _ time.Duration) (string, http.Header, error) {
	return "https://bucket.example/" + sha, nil, nil
}

func TestAttachmentsLiveInTheBucket(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bus.db")
	files := blobstore.Dir(path + ".files")
	s, err := Open(ctx, path, files)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	post := func(text, data string) (bus.PostResult, error) {
		return s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: text,
			Attachments: []bus.AttachmentInput{{Name: "a.txt", Data: []byte(data)}}})
	}
	if _, err := post("before", "old"); err != nil {
		t.Fatal(err)
	}
	b := &fakeBucket{held: map[string][]byte{}}
	s.UseBucket(b)

	res, err := post("after", "new")
	if err != nil {
		t.Fatal(err)
	}
	sha := res.Message.Attachments[0].SHA256
	if string(b.held[sha]) != "new" {
		t.Fatalf("bucket holds %v", b.held)
	}
	if _, err := os.Stat(files.File(sha)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the post left a local copy: %v", err)
	}
	for text, sha := range map[string]string{"old": blob.Sum([]byte("old")), "new": sha} {
		_, p, err := s.Attachment(ctx, sha)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(p); string(got) != text {
			t.Fatalf("%s holds %q, want %q", p, got, text)
		}
	}

	stored := []bus.Attachment{{Name: "a.txt", SHA256: sha}}
	if res, err = s.PostStored(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "sent"}, stored); err != nil || res.Message.Attachments[0].Size != 3 {
		t.Fatalf("stored post = %+v, %v", res, err)
	}
	stored[0].SHA256 = blob.Sum([]byte("never uploaded"))
	if _, err := s.PostStored(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "ghost"}, stored); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("a post of a missing blob: %v", err)
	}

	b.down = errors.New("bucket is down")
	if _, err := post("down", "lost"); !errors.Is(err, b.down) {
		t.Fatalf("post with the bucket down: %v", err)
	}
	msgs, err := s.Read(ctx, bus.ReadFilter{Channel: "c"})
	if err != nil || len(msgs) != 3 {
		t.Fatalf("%d messages, %v", len(msgs), err)
	}
}
