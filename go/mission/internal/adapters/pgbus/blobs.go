package pgbus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/ports/bus"
)

func putBlob(ctx context.Context, tx q, sha string, data []byte) error {
	if !blobstore.ValidSHA(sha) || data != nil && blobstore.Sum(data) != sha {
		return fmt.Errorf("%w: blob bytes do not hash to %s", bus.ErrInvalid, sha)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO blobs(sha256, data) VALUES (?, ?) ON CONFLICT DO NOTHING`, sha, data)
	return err
}

func (s *Store) Put(ctx context.Context, sha string, data []byte) error {
	if s.bucket != nil {
		if blobstore.Sum(data) != sha {
			return fmt.Errorf("%w: blob bytes do not hash to %s", bus.ErrInvalid, sha)
		}
		return s.bucket.Put(ctx, sha, data)
	}
	return putBlob(ctx, s.q(), sha, data)
}

func (s *Store) PresignBlob(method, sha string) (string, http.Header, error) {
	if s.bucket == nil {
		return "", nil, nil
	}
	return s.bucket.Presign(method, sha, blobstore.PresignTTL)
}

// Path is the local cache file for a blob, fetched from the database once.
func (s *Store) Path(ctx context.Context, sha string) (string, error) {
	if !blobstore.ValidSHA(sha) {
		return "", fmt.Errorf("%w: blob %q is not a SHA-256", bus.ErrInvalid, sha)
	}
	if p, err := s.cache.Path(ctx, sha); err == nil {
		return p, nil
	}
	var data []byte
	err := s.q().QueryRowContext(ctx, `SELECT data FROM blobs WHERE sha256 = ?`, sha).Scan(&data)
	switch {
	case (errors.Is(err, sql.ErrNoRows) || err == nil && data == nil) && s.bucket != nil:
		if data, err = s.bucket.Get(ctx, sha); err != nil {
			return "", err
		}
	case errors.Is(err, sql.ErrNoRows) || err == nil && data == nil:
		return "", fmt.Errorf("%w: blob %s", bus.ErrNotFound, sha)
	case err != nil:
		return "", err
	}
	if err := s.cache.Put(ctx, sha, data); err != nil {
		return "", err
	}
	return s.cache.Path(ctx, sha)
}

func (s *Store) SaveBlob(ctx context.Context, data []byte) (string, error) {
	sha := blobstore.Sum(data)
	return sha, s.Put(ctx, sha, data)
}

func (s *Store) BlobPath(sha string) string {
	p, _ := s.Path(context.Background(), sha)
	return p
}

// Attachment finds an attachment by its id or SHA-256 and returns the path of its bytes.
func (s *Store) Attachment(ctx context.Context, ref string) (bus.Attachment, string, error) {
	query := `SELECT id, name, content_type, size, sha256 FROM attachments WHERE `
	var arg any = ref
	switch id, err := strconv.ParseInt(ref, 10, 64); {
	case err == nil && id > 0:
		query, arg = query+`id = ?`, id
	case blobstore.ValidSHA(strings.ToLower(ref)):
		query, arg = query+`sha256 = ? ORDER BY id LIMIT 1`, strings.ToLower(ref)
	default:
		return bus.Attachment{}, "", fmt.Errorf("%w: attachment %q is not an id or a SHA-256", bus.ErrInvalid, ref)
	}
	var a bus.Attachment
	err := s.q().QueryRowContext(ctx, query, arg).Scan(&a.ID, &a.Name, &a.ContentType, &a.Size, &a.SHA256)
	if errors.Is(err, sql.ErrNoRows) {
		return a, "", fmt.Errorf("%w: attachment %s", bus.ErrNotFound, ref)
	}
	if err != nil {
		return a, "", err
	}
	path, err := s.Path(ctx, a.SHA256)
	if err != nil {
		return a, "", fmt.Errorf("%w: attachment %s bytes: %v", bus.ErrNotFound, ref, err)
	}
	return a, path, nil
}

func (s *Store) Stored() bool { return s.bucket != nil }
