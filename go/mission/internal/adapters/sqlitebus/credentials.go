package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"mission.local/prototype/internal/ports/bus"
)

func (s *Store) Credential(ctx context.Context, name string) (string, int64, error) {
	var sealed string
	var version int64
	err := s.db.QueryRowContext(ctx, `SELECT sealed, version FROM credentials WHERE name = ?`, name).Scan(&sealed, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return sealed, version, err
}

func (s *Store) SwapCredential(ctx context.Context, name, sealed string, version int64) (bool, error) {
	if name == "" || sealed == "" || version < 0 {
		return false, fmt.Errorf("%w: credential %q", bus.ErrInvalid, name)
	}
	if version == 0 {
		n, err := affected(s.db.ExecContext(ctx, `INSERT INTO credentials(name, sealed, version, updated_at) VALUES (?, ?, 1, ?)
ON CONFLICT(name) DO NOTHING`, name, sealed, s.stamp()))
		return n == 1, err
	}
	n, err := affected(s.db.ExecContext(ctx, `UPDATE credentials SET sealed = ?, version = version + 1, updated_at = ?
WHERE name = ? AND version = ?`, sealed, s.stamp(), name, version))
	return n == 1, err
}
