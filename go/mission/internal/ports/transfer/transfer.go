package transfer

import (
	"context"

	"mission.local/prototype/internal/ports/missions"
)

type Table struct {
	Name    string
	Columns []string
	Rows    [][]any
	LastID  int64
}

type Source interface {
	Missions(ctx context.Context, f missions.Filter) ([]missions.Doc, error)
	Relocate(ctx context.Context, to string, copy func([]Table) error) (backup string, err error)
}

type Loaded struct {
	Rows    map[string]int
	Cleaned int
	Present bool
}

type Target interface {
	Load(ctx context.Context, tables []Table, dry bool) (Loaded, error)
}

type File struct {
	SHA  string
	Path string
}
