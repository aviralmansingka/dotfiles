package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
)

// Dir keeps each blob at DIR/<sha256>.
type Dir string

func (d Dir) File(sha string) string {
	if !blob.ValidSHA(sha) {
		return ""
	}
	return filepath.Join(string(d), sha)
}

// Put writes data once. A rename makes the file appear whole, so an existing
// blob is complete and is kept.
func (d Dir) Put(_ context.Context, sha string, data []byte) error {
	if err := blob.Check(sha, data); err != nil {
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
	if err := blob.Check(sha, nil); err != nil {
		return "", err
	}
	path := d.File(sha)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("%w: blob %s: %v", bus.ErrNotFound, sha, err)
	}
	return path, nil
}

func (d Dir) List() ([]string, error) {
	entries, err := os.ReadDir(string(d))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var out []string
	for _, e := range entries {
		if blob.ValidSHA(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, err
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
