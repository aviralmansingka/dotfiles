package sqlitebus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func TestUnfurlCacheAndRemovePreview(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	ctx := context.Background()
	const url = "https://github.com/o/r/pull/7"
	if _, err := s.CachedUnfurl(ctx, url); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("empty cache: %v", err)
	}
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	card := bus.Unfurl{URL: url, Kind: bus.UnfurlGitHub, Title: "Add rich content", State: "open",
		Fields: []bus.UnfurlField{{Key: "ci", Value: "passing"}}, FetchedAt: at}
	if err := s.SaveUnfurl(ctx, card); err != nil {
		t.Fatal(err)
	}
	card.State = "merged"
	if err := s.SaveUnfurl(ctx, card); err != nil {
		t.Fatal(err)
	}
	got, err := s.CachedUnfurl(ctx, url)
	if err != nil || got.State != "merged" || got.Field("ci") != "passing" || !got.FetchedAt.Equal(at) {
		t.Fatalf("cached = %+v, %v", got, err)
	}
	if err := s.SaveUnfurl(ctx, bus.Unfurl{URL: url}); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("a card without a kind: %v", err)
	}

	p, err := s.Post(ctx, bus.PostInput{Channel: "general", Author: "ana", Text: "see " + url})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HideUnfurls(ctx, "ana", 999); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("hide a missing message: %v", err)
	}
	for range 2 {
		if err := s.HideUnfurls(ctx, "ana", p.Message.ID); err != nil {
			t.Fatal(err)
		}
	}
	hidden, err := s.HiddenUnfurls(ctx, []int64{p.Message.ID, 999})
	if err != nil || !hidden[p.Message.ID] || hidden[999] || len(hidden) != 1 {
		t.Fatalf("hidden = %v, %v", hidden, err)
	}
}

func TestURLsInText(t *testing.T) {
	got := bus.URLs("see https://github.com/o/r/pull/7, and (https://linear.app/x/issue/AB-1/slug). " +
		"`https://x.io/a` https://github.com/o/r/pull/7 https://a.io/1 https://a.io/2")
	want := []string{"https://github.com/o/r/pull/7", "https://linear.app/x/issue/AB-1/slug", "https://x.io/a"}
	if len(got) != len(want) {
		t.Fatalf("URLs = %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("URLs = %q, want %q", got, want)
		}
	}
}

func TestBlobsForImageLinks(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	sha, err := s.SaveBlob(context.Background(), []byte("png bytes"))
	if err != nil || len(sha) != 64 {
		t.Fatalf("SaveBlob = %q, %v", sha, err)
	}
	data, err := os.ReadFile(s.BlobPath(sha))
	if err != nil || string(data) != "png bytes" {
		t.Fatalf("blob = %q, %v", data, err)
	}
	if s.BlobPath("../../etc/passwd") != "" || s.BlobPath(strings.Repeat("Z", 64)) != "" {
		t.Fatal("BlobPath takes only a SHA-256")
	}
}
