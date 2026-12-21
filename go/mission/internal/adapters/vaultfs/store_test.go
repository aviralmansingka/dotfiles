package vaultfs

import (
	"os"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func labVault(t *testing.T) *Store {
	t.Helper()
	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("..", "..", "..", "tapes", "drive", "fixtures", "lab-vault"))); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestReadsALegacyLedger(t *testing.T) {
	s := labVault(t)
	r, err := s.Read("sandbox/harness-smoke")
	if err != nil {
		t.Fatal(err)
	}
	if r.Mission.Title != "Smoke-test the trooper harnesses" || len(r.Mission.Steps) != 4 || r.State.Active != "run-3" ||
		r.State.Checkpoints["C01"].Status != mission.CheckpointAccepted || r.DefinitionHash == "" || r.Handle != "sandbox/harness-smoke" {
		t.Fatalf("read %+v", r)
	}
	all, err := s.List()
	if err != nil || len(all) < 5 {
		t.Fatalf("listed %d missions: %v", len(all), err)
	}
	repos, err := s.Repos()
	if err != nil || len(repos) != 1 || repos[0].Tracker != "vault" || repos[0].Bindings["homelab"] != "/srv/sandbox" {
		t.Fatalf("repos %+v, %v", repos, err)
	}
	if _, err := s.Read("sandbox/missing"); err == nil {
		t.Fatal("read a missing mission")
	}
}

func TestVaultRefusesPathTraversal(t *testing.T) {
	s := labVault(t)
	if _, err := s.Path("..", "outside"); err == nil {
		t.Fatal("path escaped the mission store")
	}
	if _, err := s.Dir("sandbox/../../etc"); err == nil {
		t.Fatal("handle escaped the mission store")
	}
	outside := t.TempDir()
	d, _ := s.Dir("sandbox/harness-smoke")
	if err := os.Symlink(outside, filepath.Join(d, "linked")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Path("sandbox", "harness-smoke", "linked", "x"); err == nil {
		t.Fatal("followed a symlink out of the mission store")
	}
}
