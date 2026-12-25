package sqlitebus

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
)

func (s *Store) CachedUnfurl(ctx context.Context, url string) (bus.Unfurl, error) {
	var card string
	err := s.db.QueryRowContext(ctx, `SELECT card FROM unfurls WHERE url = ?`, url).Scan(&card)
	if errors.Is(err, sql.ErrNoRows) {
		return bus.Unfurl{}, fmt.Errorf("%w: unfurl %s", bus.ErrNotFound, url)
	}
	if err != nil {
		return bus.Unfurl{}, err
	}
	var u bus.Unfurl
	return u, json.Unmarshal([]byte(card), &u)
}

func (s *Store) SaveUnfurl(ctx context.Context, u bus.Unfurl) error {
	if u.URL == "" || u.Kind == "" {
		return fmt.Errorf("%w: unfurl %+v", bus.ErrInvalid, u)
	}
	if u.FetchedAt.IsZero() {
		u.FetchedAt = s.now()
	}
	card, err := json.Marshal(u)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO unfurls(url, card, fetched_at) VALUES (?, ?, ?)
ON CONFLICT(url) DO UPDATE SET card = excluded.card, fetched_at = excluded.fetched_at`, u.URL, string(card), u.FetchedAt.UTC().Format(timeLayout))
	return err
}

func (s *Store) HideUnfurls(ctx context.Context, actor string, id int64) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM messages WHERE id = ?)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("%w: message %d", bus.ErrNotFound, id)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO unfurl_hidden(message, actor, hidden_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, id, actor, s.stamp())
		return err
	})
}

func (s *Store) HiddenUnfurls(ctx context.Context, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT message FROM unfurl_hidden WHERE message IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (s *Store) SaveBlob(ctx context.Context, data []byte) (string, error) {
	sha := blob.Sum(data)
	return sha, s.Put(ctx, sha, data)
}

func (s *Store) BlobPath(sha string) string {
	if s.bucket == nil {
		return s.blobs.File(sha)
	}
	p, _ := s.Path(context.Background(), sha)
	return p
}

func (s *Store) Put(ctx context.Context, sha string, data []byte) error {
	if s.bucket != nil {
		return s.bucket.Put(ctx, sha, data)
	}
	return s.blobs.Put(ctx, sha, data)
}

func (s *Store) Path(ctx context.Context, sha string) (string, error) {
	path, err := s.blobs.Path(ctx, sha)
	if s.bucket == nil || !errors.Is(err, bus.ErrNotFound) {
		return path, err
	}
	data, err := s.bucket.Get(ctx, sha)
	if err != nil {
		return "", err
	}
	if err := s.blobs.Put(ctx, sha, data); err != nil {
		return "", err
	}
	return s.blobs.Path(ctx, sha)
}

func (s *Store) Stored() bool { return s.bucket != nil }

func (s *Store) PresignBlob(method, sha string) (string, http.Header, error) {
	if s.bucket == nil {
		return "", nil, nil
	}
	return s.bucket.Presign(method, sha, blob.PresignTTL)
}
