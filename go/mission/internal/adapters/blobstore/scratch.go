package blobstore

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// ScratchBucket is a fresh bucket in the S3 store at $MISSION_TEST_S3
// (http://KEY:SECRET@HOST:PORT, e.g. MinIO); tests skip without it. It also
// sets MISSION_R2_* so a store opened in the test uses the bucket.
func ScratchBucket(t testing.TB) *S3 {
	t.Helper()
	base := os.Getenv("MISSION_TEST_S3")
	if base == "" {
		t.Skip("set MISSION_TEST_S3=http://KEY:SECRET@HOST:PORT to run the bucket tests")
	}
	scheme, rest, _ := strings.Cut(base, "://")
	cred, host, _ := strings.Cut(rest, "@")
	key, secret, _ := strings.Cut(cred, ":")
	raw := make([]byte, 6)
	rand.Read(raw)
	s := &S3{Endpoint: scheme + "://" + host, Region: "auto", Bucket: "t-" + hex.EncodeToString(raw), AccessKey: key, SecretKey: secret,
		HTTP: &http.Client{Transport: &http.Transport{}}, Now: time.Now}
	u, err := Presign(http.MethodPut, s.Endpoint+"/"+s.Bucket, nil, unsignedPayload, s.Region, key, secret, time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPut, u, nil)
	resp, err := s.HTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("create bucket %s: %s", s.Bucket, resp.Status)
	}
	t.Setenv("MISSION_R2_ENDPOINT", s.Endpoint)
	t.Setenv("MISSION_R2_BUCKET", s.Bucket)
	t.Setenv("MISSION_R2_ACCESS_KEY_ID", key)
	t.Setenv("MISSION_R2_SECRET_ACCESS_KEY", secret)
	return s
}
