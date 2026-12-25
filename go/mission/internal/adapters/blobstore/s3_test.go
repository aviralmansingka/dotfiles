package blobstore

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
)

func TestPresignMatchesTheAWSExample(t *testing.T) {
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	got, err := Presign(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil, unsignedPayload, "us-east-1",
		"AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", at, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	want := "https://examplebucket.s3.amazonaws.com/test.txt?X-Amz-Algorithm=AWS4-HMAC-SHA256" +
		"&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Date=20130524T000000Z" +
		"&X-Amz-Expires=86400&X-Amz-SignedHeaders=host" +
		"&X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if got != want {
		t.Fatalf("presigned\n got %s\nwant %s", got, want)
	}
}

func TestR2PresignsAPutBoundToTheHash(t *testing.T) {
	t.Setenv("MISSION_R2_ACCOUNT_ID", "acct")
	t.Setenv("MISSION_R2_BUCKET", "mission")
	t.Setenv("MISSION_R2_ACCESS_KEY_ID", "key")
	t.Setenv("MISSION_R2_SECRET_ACCESS_KEY", "secret")
	s, err := R2FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	sha := blob.Sum([]byte("hi"))
	u, header, err := s.Presign(http.MethodPut, sha, blob.PresignTTL)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(u, "https://acct.r2.cloudflarestorage.com/mission/"+sha+"?") ||
		!strings.Contains(u, "%2F20260102%2Fauto%2Fs3%2Faws4_request") ||
		!strings.Contains(u, "X-Amz-SignedHeaders=host%3Bx-amz-checksum-sha256") || !strings.Contains(u, "X-Amz-Expires=900") {
		t.Fatalf("url = %s", u)
	}
	if len(header) != 1 || header.Get("X-Amz-Checksum-Sha256") != "j0NDRmSPa5bfid2pAcUXaxCm2Dlh3TwayItZstwyeqQ=" {
		t.Fatalf("header = %v", header)
	}
	bare, sig, _ := strings.Cut(u, "&X-Amz-Signature=")
	again, err := Presign(http.MethodPut, strings.SplitN(bare, "?", 2)[0], header, "UNSIGNED-PAYLOAD", "auto", "key", "secret", s.Now(), blob.PresignTTL)
	if err != nil || !strings.HasSuffix(again, "&X-Amz-Signature="+sig) {
		t.Fatalf("R2 checks a presigned upload as UNSIGNED-PAYLOAD; got %s", u)
	}
	if _, _, err := s.Presign(http.MethodGet, "../etc", blob.PresignTTL); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("a non-hash key: %v", err)
	}
}

func TestR2FromEnvNeedsEveryKeyOrNone(t *testing.T) {
	if s, err := R2FromEnv(); s != nil || err != nil {
		t.Fatalf("unset = %v, %v", s, err)
	}
	t.Setenv("MISSION_R2_BUCKET", "mission")
	if _, err := R2FromEnv(); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("partial = %v", err)
	}
}

func TestS3RoundTrip(t *testing.T) {
	s := ScratchBucket(t)
	ctx := context.Background()
	data := []byte("boot ok\n")
	sha := blob.Sum(data)
	if _, err := s.Size(ctx, sha); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("missing blob: %v", err)
	}
	if err := s.Put(ctx, sha, data); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Size(ctx, sha); err != nil || n != int64(len(data)) {
		t.Fatalf("size = %d, %v", n, err)
	}
	if got, err := s.Get(ctx, sha); err != nil || string(got) != string(data) {
		t.Fatalf("get = %q, %v", got, err)
	}
	u, header, err := s.Presign(http.MethodPut, blob.Sum([]byte("other")), blob.PresignTTL)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPut, u, strings.NewReader("tampered"))
	for k := range header {
		req.Header.Set(k, header.Get(k))
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode < 300 {
		t.Fatalf("the bucket stored bytes that do not hash to their key: %s", resp.Status)
	}
}
