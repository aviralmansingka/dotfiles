package blobstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

// Blobs keeps attachment bytes by their SHA-256. Put is idempotent; Path is a
// local file holding the bytes.
type Blobs interface {
	Put(ctx context.Context, sha string, data []byte) error
	Path(ctx context.Context, sha string) (string, error)
}

func ValidSHA(sha string) bool {
	return len(sha) == 64 && strings.Trim(sha, "0123456789abcdef") == ""
}

func Sum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func check(sha string, data []byte) error {
	if !ValidSHA(sha) {
		return fmt.Errorf("%w: blob %q is not a SHA-256", bus.ErrInvalid, sha)
	}
	if data != nil && Sum(data) != sha {
		return fmt.Errorf("%w: blob bytes do not hash to %s", bus.ErrInvalid, sha)
	}
	return nil
}

// Dir keeps each blob at DIR/<sha256>.
type Dir string

func (d Dir) File(sha string) string {
	if !ValidSHA(sha) {
		return ""
	}
	return filepath.Join(string(d), sha)
}

// Put writes data once. A rename makes the file appear whole, so an existing
// blob is complete and is kept.
func (d Dir) Put(_ context.Context, sha string, data []byte) error {
	if err := check(sha, data); err != nil {
		return err
	}
	dst := d.File(sha)
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return fmt.Errorf("attachment dir: %w", err)
	}
	tmp, err := os.CreateTemp(string(d), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

func (d Dir) Path(_ context.Context, sha string) (string, error) {
	if err := check(sha, nil); err != nil {
		return "", err
	}
	path := d.File(sha)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("%w: blob %s: %v", bus.ErrNotFound, sha, err)
	}
	return path, nil
}

// CacheDir is where remote blobs land on this machine.
func CacheDir() string {
	if dir := os.Getenv("MISSION_BLOB_CACHE"); dir != "" {
		return dir
	}
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "mission", "blobs")
	}
	return filepath.Join(os.TempDir(), "mission-blobs")
}
