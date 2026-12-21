package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/migrate"
)

func labVaultApp(t *testing.T) *app {
	t.Helper()
	vault := t.TempDir()
	must(t, os.CopyFS(vault, os.DirFS(filepath.Join("..", "..", "tapes", "drive", "fixtures", "lab-vault"))))
	s, e := openApp(t, vault)
	must(t, e)
	return s
}

func TestMigrateMovesTheVaultLedgerOntoTheBus(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	s := labVaultApp(t)
	if all, e := s.Store.List(); e != nil || len(all) != 0 {
		t.Fatalf("the bus starts with %d missions: %v", len(all), e)
	}
	v, e := generalCLI(t, s, "migrate", "--dry-run")
	wantCode(t, e, "migrate_refused")
	if rep := v.(migrate.Report); !rep.DryRun || len(rep.Imported()) < 4 || rep.Refused()[0].Handle != "sandbox/harness-smoke" {
		t.Fatalf("dry run: %+v", rep)
	}
	if all, _ := s.Store.List(); len(all) != 0 {
		t.Fatal("dry run wrote to the bus")
	}
	_, e = generalCLI(t, s, "migrate", "--include-active")
	must(t, e)
	r, e := s.ledger().Load("sandbox/harness-smoke")
	must(t, e)
	if r.State.Active != "run-3" || r.State.Steps["S03"].Status != "running" {
		t.Fatalf("migrated harness-smoke: %+v", r.State)
	}
	repo, e := s.Store.Repo("sandbox")
	must(t, e)
	if repo.Bindings["homelab"] != "/srv/sandbox" {
		t.Fatalf("repo %+v", repo)
	}
	p, _ := s.Store.Path("MIGRATED.md")
	if b, e := os.ReadFile(p); e != nil || !strings.Contains(string(b), "| sandbox/harness-smoke | 2 | running |") {
		t.Fatalf("receipt: %s %v", b, e)
	}
	v, e = generalCLI(t, s, "migrate", "--include-active")
	must(t, e)
	if rep := v.(migrate.Report); len(rep.Imported()) != 0 {
		t.Fatalf("second migrate imported again: %+v", rep.Imported())
	}
	if _, e := generalCLI(t, s, "migrate", "extra"); e == nil {
		t.Fatal("migrate accepted an argument")
	}
}
