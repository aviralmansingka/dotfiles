package relocate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/transfer"
)

type Files interface {
	List() ([]string, error)
	File(sha string) string
}

type Mover struct {
	Source transfer.Source
	Files  Files
	State  artifacts.Files
	Target transfer.Target
	Bucket blob.Bucket
	To     string
	done   map[string]bool
}

type Lost struct {
	Hash string `json:"hash"`
	From string `json:"from"`
	Why  string `json:"why"`
}

type Report struct {
	DryRun   bool           `json:"dry_run"`
	To       string         `json:"to"`
	Present  bool           `json:"already_copied,omitempty"`
	Rows     map[string]int `json:"rows"`
	Files    int            `json:"files"`
	Uploaded int            `json:"uploaded"`
	Cleaned  int            `json:"cleaned_text,omitempty"`
	Backup   string         `json:"backup,omitempty"`
	Lost     []Lost         `json:"missing_files,omitempty"`
}

const uploaders = 8

func (m *Mover) Run(ctx context.Context, dry bool) (Report, error) {
	rep := Report{DryRun: dry, To: m.To}
	if m.Bucket == nil {
		return rep, fmt.Errorf("%w: the files go to R2; set the MISSION_R2_* values", bus.ErrInvalid)
	}
	m.done = map[string]bool{}
	if err := m.upload(ctx, &rep, nil); err != nil {
		return rep, err
	}
	to := m.To
	if dry {
		to = ""
	}
	backup, err := m.Source.Relocate(ctx, to, func(tables []transfer.Table) error {
		if err := m.upload(ctx, &rep, tables); err != nil {
			return err
		}
		loaded, err := m.Target.Load(ctx, tables, dry)
		rep.Rows, rep.Cleaned, rep.Present = loaded.Rows, loaded.Cleaned, loaded.Present
		return err
	})
	rep.Backup = backup
	return rep, err
}

func (m *Mover) upload(ctx context.Context, rep *Report, tables []transfer.Table) error {
	found, lost, err := m.gather(ctx, tables)
	if err != nil {
		return err
	}
	rep.Lost = lost
	var todo []transfer.File
	for _, f := range found {
		if !m.done[f.SHA] {
			m.done[f.SHA] = true
			todo = append(todo, f)
		}
	}
	rep.Files += len(todo)
	if rep.DryRun {
		if len(todo) > 0 {
			if _, err := m.Bucket.Size(ctx, todo[0].SHA); err != nil && !errors.Is(err, bus.ErrNotFound) {
				return fmt.Errorf("R2: %w", err)
			}
		}
		return nil
	}
	sent, err := m.send(ctx, todo)
	rep.Uploaded += sent
	return err
}

func (m *Mover) gather(ctx context.Context, tables []transfer.Table) ([]transfer.File, []Lost, error) {
	shas, err := m.Files.List()
	if err != nil {
		return nil, nil, err
	}
	var found []transfer.File
	have := map[string]bool{}
	for _, sha := range shas {
		have[sha] = true
		found = append(found, transfer.File{SHA: sha, Path: m.Files.File(sha)})
	}
	docs, err := m.Source.Missions(ctx, missions.Filter{})
	if err != nil {
		return nil, nil, err
	}
	var lost []Lost
	lose := func(sha string, l Lost) {
		if _, err := m.Bucket.Size(ctx, sha); err != nil {
			lost = append(lost, l)
		}
	}
	for _, d := range docs {
		r, err := missions.Decode(d)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range missionstore.Evidence(r) {
			sha, ok := strings.CutPrefix(e.Hash, "sha256:")
			if !ok || !blob.ValidSHA(sha) || have[sha] {
				continue
			}
			have[sha] = true
			path, err := m.State.Path(r.Mission.Repo, r.Mission.Slug, e.Path)
			if err == nil {
				var data []byte
				if data, err = os.ReadFile(path); err == nil && mission.Digest(data) != e.Hash {
					err = errors.New("the file changed after it was recorded")
				}
			}
			if err != nil {
				lose(sha, Lost{Hash: e.Hash, From: d.Handle + " " + e.Path, Why: err.Error()})
				continue
			}
			found = append(found, transfer.File{SHA: sha, Path: path})
		}
	}
	for _, ref := range []struct{ table, column string }{{"attachments", "sha256"}, {"dispatch_sessions", "state"}} {
		for _, sha := range values(tables, ref.table, ref.column) {
			if sha != "" && !have[sha] {
				have[sha] = true
				lose(sha, Lost{Hash: "sha256:" + sha, From: ref.table, Why: "no such file beside the bus"})
			}
		}
	}
	return found, lost, nil
}

func values(tables []transfer.Table, name, column string) []string {
	var out []string
	for _, t := range tables {
		col := slices.Index(t.Columns, column)
		if t.Name != name || col < 0 {
			continue
		}
		for _, r := range t.Rows {
			if v, ok := r[col].(string); ok {
				out = append(out, v)
			}
		}
	}
	return out
}

func (m *Mover) send(ctx context.Context, files []transfer.File) (int, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	queue := make(chan transfer.File)
	var wg sync.WaitGroup
	var mu sync.Mutex
	sent := 0
	for range uploaders {
		wg.Go(func() {
			for f := range queue {
				fresh, err := m.put(ctx, f)
				if err != nil {
					cancel(fmt.Errorf("upload %s: %w", f.Path, err))
					return
				}
				if fresh {
					mu.Lock()
					sent++
					mu.Unlock()
				}
			}
		})
	}
feed:
	for _, f := range files {
		select {
		case queue <- f:
		case <-ctx.Done():
			break feed
		}
	}
	close(queue)
	wg.Wait()
	return sent, context.Cause(ctx)
}

func (m *Mover) put(ctx context.Context, f transfer.File) (bool, error) {
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return false, err
	}
	size, err := m.Bucket.Size(ctx, f.SHA)
	if err == nil && size == int64(len(data)) {
		return false, nil
	}
	if err != nil && !errors.Is(err, bus.ErrNotFound) {
		return false, err
	}
	return true, m.Bucket.Put(ctx, f.SHA, data)
}
