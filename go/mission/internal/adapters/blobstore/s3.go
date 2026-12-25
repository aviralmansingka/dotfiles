package blobstore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
)

const unsignedPayload = "UNSIGNED-PAYLOAD"

// S3 keeps each blob at BUCKET/<sha256> in an S3-compatible store (R2).
type S3 struct {
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	HTTP      *http.Client
	Now       func() time.Time
}

// R2FromEnv is the bucket MISSION_R2_* names, or nil when R2 is not configured.
func R2FromEnv() (*S3, error) {
	get := os.Getenv
	bucket, key, secret := get("MISSION_R2_BUCKET"), get("MISSION_R2_ACCESS_KEY_ID"), get("MISSION_R2_SECRET_ACCESS_KEY")
	endpoint := get("MISSION_R2_ENDPOINT")
	if account := get("MISSION_R2_ACCOUNT_ID"); endpoint == "" && account != "" {
		endpoint = "https://" + account + ".r2.cloudflarestorage.com"
	}
	if bucket == "" && key == "" && secret == "" && endpoint == "" {
		return nil, nil
	}
	if bucket == "" || key == "" || secret == "" || endpoint == "" {
		return nil, fmt.Errorf("%w: R2 needs MISSION_R2_ACCOUNT_ID (or MISSION_R2_ENDPOINT), MISSION_R2_BUCKET, MISSION_R2_ACCESS_KEY_ID and MISSION_R2_SECRET_ACCESS_KEY", bus.ErrInvalid)
	}
	region := get("MISSION_R2_REGION")
	if region == "" {
		region = "auto"
	}
	return &S3{Endpoint: strings.TrimSuffix(endpoint, "/"), Region: region, Bucket: bucket, AccessKey: key, SecretKey: secret,
		HTTP: &http.Client{}, Now: time.Now}, nil
}

// Presign is a URL for one GET, HEAD or PUT of a blob. A PUT also needs the
// returned headers: the store refuses bytes that do not hash to sha.
func (s *S3) Presign(method, sha string, ttl time.Duration) (string, http.Header, error) {
	if !blob.ValidSHA(sha) {
		return "", nil, fmt.Errorf("%w: blob %q is not a SHA-256", bus.ErrInvalid, sha)
	}
	header := http.Header{}
	if method == http.MethodPut {
		sum, _ := hex.DecodeString(sha)
		header.Set("X-Amz-Checksum-Sha256", base64.StdEncoding.EncodeToString(sum))
	}
	u := s.Endpoint + "/" + s.Bucket + "/" + sha
	signed, err := Presign(method, u, header, unsignedPayload, s.Region, s.AccessKey, s.SecretKey, s.Now(), ttl)
	return signed, header, err
}

// Presign signs rawURL with AWS Signature Version 4 in the query string.
func Presign(method, rawURL string, header http.Header, payload, region, accessKey, secretKey string, now time.Time, ttl time.Duration) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	now = now.UTC()
	day, stamp := now.Format("20060102"), now.Format("20060102T150405Z")
	scope := day + "/" + region + "/s3/aws4_request"
	names := []string{"host"}
	canonHeaders := "host:" + u.Host + "\n"
	var extra []string
	for k := range header {
		extra = append(extra, strings.ToLower(k))
	}
	sort.Strings(extra)
	for _, k := range extra {
		names = append(names, k)
		canonHeaders += k + ":" + strings.TrimSpace(header.Get(k)) + "\n"
	}
	signedHeaders := strings.Join(names, ";")
	q := u.Query()
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", accessKey+"/"+scope)
	q.Set("X-Amz-Date", stamp)
	q.Set("X-Amz-Expires", strconv.Itoa(int(ttl/time.Second)))
	q.Set("X-Amz-SignedHeaders", signedHeaders)
	query := strings.ReplaceAll(q.Encode(), "+", "%20")
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonical := strings.Join([]string{method, path, query, canonHeaders, signedHeaders, payload}, "\n")
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hexSum([]byte(canonical))
	key := []byte("AWS4" + secretKey)
	for _, part := range []string{day, region, "s3", "aws4_request"} {
		key = mac(key, part)
	}
	u.RawQuery = query + "&X-Amz-Signature=" + hex.EncodeToString(mac(key, toSign))
	return u.String(), nil
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func hexSum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *S3) do(ctx context.Context, method, sha string, body []byte) (*http.Response, error) {
	u, header, err := s.Presign(method, sha, blob.PresignTTL)
	if err != nil {
		return nil, err
	}
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, r)
	if err != nil {
		return nil, err
	}
	for k := range header {
		req.Header.Set(k, header.Get(k))
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, fmt.Errorf("%w: blob %s", bus.ErrNotFound, sha)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("bucket: %s %s: %s: %s", method, sha, resp.Status, strings.TrimSpace(string(msg)))
	}
	return resp, nil
}

func (s *S3) Put(ctx context.Context, sha string, data []byte) error {
	if err := blob.Check(sha, data); err != nil {
		return err
	}
	resp, err := s.do(ctx, http.MethodPut, sha, data)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// Size is the stored length of a blob, or ErrNotFound.
func (s *S3) Size(ctx context.Context, sha string) (int64, error) {
	resp, err := s.do(ctx, http.MethodHead, sha, nil)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.ContentLength, nil
}

func (s *S3) Get(ctx context.Context, sha string) ([]byte, error) {
	resp, err := s.do(ctx, http.MethodGet, sha, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, bus.MaxAttachmentSize+1))
	if err != nil {
		return nil, err
	}
	return data, blob.Check(sha, data)
}
