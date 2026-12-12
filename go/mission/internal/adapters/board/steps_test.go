package board

import (
	"maps"
	"path/filepath"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	ui "mission.local/prototype/internal/ui/holotable"
)

func TestBoardTrackerAndLocalRuns(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	ctx := t.Context()
	bus, err := sqlitebus.Open(ctx, filepath.Join(root, "bus.db"))
	check(err)
	defer bus.Close()
	now := time.Now().UTC()
	store := func(name string) *vaultfs.Store {
		v, err := vaultfs.Open(filepath.Join(root, name), vaultfs.WithLockDir(t.TempDir()))
		check(err)
		_, err = v.AddRepo("repo", root, "")
		check(err)
		return v
	}
	tracker, local := store("tracker"), store("local")
	src := &Source{Tracker: tracker, Vault: local, Bus: bus, Now: func() time.Time { return now }}
	for _, v := range []*vaultfs.Store{tracker, local} {
		title, actor := "Tracker title", "remote"
		if v == local {
			title, actor = "Old title", "trooper-local-1"
		}
		r, err := v.Create(mission.Mission{Repo: "repo", Slug: "check", Steps: []mission.Step{{ID: "S01", Title: title}}})
		check(err)
		_, err = v.Update(r.Handle, "seed", func(r *mission.Record) error {
			s := &r.State
			s.Status, s.Active = "running", actor
			s.Steps["S01"] = mission.StepState{Status: "running", Attempt: actor}
			s.Attempts = []mission.Attempt{{ID: actor, Agent: actor, Step: "S01", Status: "running", Harness: "pi", Machine: "host", Started: now.Add(-time.Minute).Format(time.RFC3339Nano),
				Progress: []mission.Progress{{At: now.Add(-time.Minute).Format(time.RFC3339Nano), Summary: "First"}},
				Events:   []mission.Event{{At: now.Format(time.RFC3339Nano), Type: "note", Summary: "Latest", Model: "observed"}}}}
			return nil
		})
		check(err)
		if v == tracker {
			row, history, err := src.Get(ctx, "repo/check/S01")
			check(err)
			if row.Actor != "" || row.Machine != "" || row.Harness != "" || row.Claim != nil || len(history) != 1 {
				t.Fatalf("remote run leaked: %+v", row)
			}
		}
	}
	check(bus.Beat(ctx, "trooper-local-1", now))
	before := boardFiles(t, root)
	rows, err := src.List(ctx, ui.BoardFilter{Group: "running", Role: "trooper", Harness: "pi"})
	check(err)
	row, history, err := src.Get(ctx, "repo/check/S01")
	check(err)
	if !maps.Equal(before, boardFiles(t, root)) {
		t.Error("List or Get modified a store")
	}
	if len(rows) != 1 || rows[0].Title != "Tracker title" || rows[0].Actor != "trooper-local-1" || row.Model != "observed" || row.Update != "Latest" || history[len(history)-1].Note != row.Update {
		t.Fatalf("rows %+v, history %+v", rows, history)
	}
}
