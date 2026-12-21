package migrate

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

func labVault(t *testing.T) *vaultfs.Store {
	t.Helper()
	dst := t.TempDir()
	src := filepath.Join("..", "..", "..", "tapes", "drive", "fixtures", "lab-vault")
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	v, err := vaultfs.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func outcomes(rep Report) map[string]Outcome {
	out := map[string]Outcome{}
	for _, o := range rep.Missions {
		out[o.Handle] = o
	}
	return out
}

func TestDryRunWritesNothingAndRefusesLiveClaims(t *testing.T) {
	v, f := labVault(t), missionstest.NewFake()
	m := &Importer{Legacy: v, Missions: f, Repos: f}
	rep, err := m.Run(context.Background(), Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	got := outcomes(rep)
	if smoke := got["sandbox/harness-smoke"]; smoke.Action != Refused || smoke.Revision != 2 || smoke.Status != "running" {
		t.Fatalf("harness-smoke = %+v", smoke)
	}
	if len(rep.Missions) < 4 || len(rep.Repos) != 1 || rep.Repos[0].Action != Import || rep.Repos[0].Bindings["homelab"] != "/srv/sandbox" {
		t.Fatalf("report %+v", rep)
	}
	if docs, _ := f.Missions(context.Background(), missions.Filter{}); len(docs) != 0 {
		t.Fatalf("dry run imported %d missions", len(docs))
	}
	if _, err := f.MissionRepo(context.Background(), "sandbox"); err == nil {
		t.Fatal("dry run registered the repo")
	}
}

func TestImportIsLosslessAndIdempotent(t *testing.T) {
	v, f := labVault(t), missionstest.NewFake()
	m := &Importer{Legacy: v, Missions: f, Repos: f}
	rep, err := m.Run(context.Background(), Options{IncludeActive: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Refused()) != 0 || len(rep.Imported()) != len(rep.Missions) {
		t.Fatalf("report %+v", rep)
	}
	legacy, err := v.Read("sandbox/harness-smoke")
	if err != nil {
		t.Fatal(err)
	}
	d, err := f.Mission(context.Background(), "sandbox/harness-smoke")
	if err != nil {
		t.Fatal(err)
	}
	got, err := missions.Decode(d)
	if err != nil {
		t.Fatal(err)
	}
	mission.NormalizeMission(&got.Mission)
	if got.State.Active != "run-3" || got.State.Checkpoints["C01"].Status != mission.CheckpointAccepted || len(got.State.Attempts) != 3 ||
		got.DefinitionHash != legacy.DefinitionHash || got.State.SpecHash != legacy.State.SpecHash || got.Mission.Steps[3].Title != "Report what broke" {
		t.Fatalf("imported %+v", got.State)
	}
	repo, err := f.MissionRepo(context.Background(), "sandbox")
	if err != nil || repo.Bindings["homelab"] != "/srv/sandbox" {
		t.Fatalf("repo %+v, %v", repo, err)
	}
	again, err := m.Run(context.Background(), Options{IncludeActive: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range again.Missions {
		if o.Action != Present {
			t.Fatalf("second run: %+v", o)
		}
	}
	if again.Repos[0].Action != Present {
		t.Fatalf("second run repo: %+v", again.Repos[0])
	}
}

func TestImportRefusesAMovedOrForeignRecord(t *testing.T) {
	v, f := labVault(t), missionstest.NewFake()
	m := &Importer{Legacy: v, Missions: f, Repos: f}
	if _, err := m.Run(context.Background(), Options{Only: "sandbox/next-up"}); err != nil {
		t.Fatal(err)
	}
	d, err := v.Dir("sandbox/next-up")
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(d, "state.md")
	b, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte(regexp.MustCompile(`(?m)^revision: \d+$`).ReplaceAllString(string(b), "revision: 9")), 0o600); err != nil {
		t.Fatal(err)
	}

	rep, err := m.Run(context.Background(), Options{Only: "sandbox/next-up"})
	if err != nil {
		t.Fatal(err)
	}
	if o := outcomes(rep)["sandbox/next-up"]; o.Action != Refused || len(rep.Missions) != 1 {
		t.Fatalf("moved vault record: %+v", rep.Missions)
	}
}
