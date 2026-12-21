package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/migrate"
)

func labVaultApp(t *testing.T) (*app, string) {
	t.Helper()
	vault := t.TempDir()
	must(t, os.CopyFS(vault, os.DirFS(filepath.Join("..", "..", "tapes", "drive", "fixtures", "lab-vault"))))
	evidence := filepath.Join(vault, "6_missions", "sandbox", "harness-smoke", "artifacts", "001", "step-01.md")
	must(t, os.MkdirAll(filepath.Dir(evidence), 0o700))
	must(t, os.WriteFile(evidence, []byte("claude, codex and pi answer --help\n"), 0o600))
	s, e := openApp(t, t.TempDir())
	must(t, e)
	return s, vault
}

func TestMigrateMovesTheVaultLedgerOntoTheBus(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	s, vault := labVaultApp(t)
	if all, e := s.Store.List(); e != nil || len(all) != 0 {
		t.Fatalf("the bus starts with %d missions: %v", len(all), e)
	}
	v, e := generalCLI(t, s, "migrate", "--vault", vault, "--dry-run")
	wantCode(t, e, "migrate_refused")
	if rep := v.(migrate.Report); !rep.DryRun || len(rep.Imported()) < 4 || rep.Refused()[0].Handle != "sandbox/harness-smoke" {
		t.Fatalf("dry run: %+v", rep)
	}
	if all, _ := s.Store.List(); len(all) != 0 {
		t.Fatal("dry run wrote to the bus")
	}
	_, e = generalCLI(t, s, "migrate", "--vault", vault, "--include-active")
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
	copied, e := s.Store.Path("sandbox", "harness-smoke", "artifacts", "001", "step-01.md")
	must(t, e)
	if b, e := os.ReadFile(copied); e != nil || string(b) != "claude, codex and pi answer --help\n" {
		t.Fatalf("artifact not copied to the state dir: %q %v", b, e)
	}
	p := filepath.Join(vault, "6_missions", "MIGRATED.md")
	if b, e := os.ReadFile(p); e != nil || !strings.Contains(string(b), "| sandbox/harness-smoke | 2 | running |") {
		t.Fatalf("receipt: %s %v", b, e)
	}
	v, e = generalCLI(t, s, "migrate", "--vault", vault, "--include-active")
	must(t, e)
	if rep := v.(migrate.Report); len(rep.Imported()) != 0 {
		t.Fatalf("second migrate imported again: %+v", rep.Imported())
	}
	if _, e := generalCLI(t, s, "migrate", "--vault", vault, "extra"); e == nil {
		t.Fatal("migrate accepted an argument")
	}
}
