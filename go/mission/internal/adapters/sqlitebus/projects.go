package sqlitebus

import (
	"context"
	"database/sql"
	"fmt"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

var _ missions.Projects = (*Store)(nil)

func (s *Store) MissionProjects(ctx context.Context) ([]mission.Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, repo, label FROM mission_projects ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []mission.Project{}
	for rows.Next() {
		var p mission.Project
		if err := rows.Scan(&p.Name, &p.Repo, &p.Label); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) PutMissionProject(ctx context.Context, p mission.Project) error {
	if err := missions.CheckProject(p); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := loadRepo(ctx, tx, p.Repo); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO mission_projects(name, repo, label) VALUES (?, ?, ?)
ON CONFLICT (name) DO UPDATE SET repo = excluded.repo, label = excluded.label`, p.Name, p.Repo, p.Label)
		return err
	})
}

func (s *Store) DeleteMissionProject(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mission_projects WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: project %s", bus.ErrNotFound, name)
	}
	return nil
}
