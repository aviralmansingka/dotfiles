package sqlitebus

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mission.local/prototype/internal/adapters/blobstore"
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
	sha := blobstore.Sum(data)
	return sha, s.blobs.Put(ctx, sha, data)
}

func (s *Store) BlobPath(sha string) string { return s.blobs.File(sha) }

func (s *Store) Put(ctx context.Context, sha string, data []byte) error {
	return s.blobs.Put(ctx, sha, data)
}

func (s *Store) Path(ctx context.Context, sha string) (string, error) { return s.blobs.Path(ctx, sha) }
