package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/app/migrate"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
)

func cmdMigrate(a Args, s *app) (any, error) {
	if a.At(1) != "" {
		return nil, mission.Problem("usage", "migrate takes no arguments: mission migrate [--vault PATH] [--dry-run] [--only REPO/SLUG] [--include-active]")
	}
	v, err := vaultfs.Open(legacyVault(a))
	if err != nil {
		return nil, err
	}
	m := &migrate.Importer{Legacy: v, Missions: s.Store.Runtime, Repos: s.Store.Registry}
	rep, err := m.Run(context.Background(), migrate.Options{DryRun: a.Has("dry-run"), IncludeActive: a.Has("include-active"), Only: a.Get("only")})
	if err != nil {
		return rep, err
	}
	for i, o := range rep.Missions {
		if o.Action == migrate.Refused {
			continue
		}
		n, err := copyArtifacts(v, s.Store.Files, o.Handle, rep.DryRun)
		if err != nil {
			return rep, fmt.Errorf("%s: copy artifacts: %w", o.Handle, err)
		}
		rep.Missions[i].Files = n
	}
	if !rep.DryRun && len(rep.Imported()) > 0 {
		if err := receipt(v, rep); err != nil {
			return rep, err
		}
	}
	if n := len(rep.Refused()); n > 0 {
		return rep, mission.Problem("migrate_refused", "%d mission(s) were not migrated; see each note and run migrate again", n)
	}
	return rep, nil
}

func receipt(v *vaultfs.Store, rep migrate.Report) error {
	p, err := v.Path("MIGRATED.md")
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Migrated to the mission bus\n\nThese missions now live on the bus. The files here are no longer read or written as the ledger.\n\n")
	b.WriteString("| Mission | Revision | Status | Migrated |\n|---|---|---|---|\n")
	at := time.Now().UTC().Format(time.RFC3339)
	for _, o := range rep.Imported() {
		fmt.Fprintf(&b, "| %s | %d | %s | %s |\n", o.Handle, o.Revision, o.Status, at)
	}
	return statefs.AtomicWrite(filepath.Clean(p), appendReceipt(p, b.String()))
}

func appendReceipt(path, next string) []byte {
	old, err := os.ReadFile(path)
	if err != nil || len(old) == 0 {
		return []byte(next)
	}
	_, rows, _ := strings.Cut(next, "|---|---|---|---|\n")
	return append(old, []byte(rows)...)
}

func legacyVault(a Args) string { return cmp.Or(a.Get("vault"), os.Getenv("MISSION_VAULT"), "~/vault") }

var ledgerFiles = map[string]bool{"mission.md": true, "state.md": true, "journal.jsonl": true, ".step-edit.yml": true}

func copyArtifacts(v *vaultfs.Store, state artifacts.Files, handle string, dry bool) (int, error) {
	src, err := v.Dir(handle)
	if err != nil {
		return 0, err
	}
	dst, err := state.Dir(handle)
	if err != nil {
		return 0, err
	}
	n := 0
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			if rel == "attempts" {
				return filepath.SkipDir
			}
			return nil
		}
		if ledgerFiles[rel] || !d.Type().IsRegular() {
			return nil
		}
		target := filepath.Join(dst, rel)
		if _, err := os.Lstat(target); err == nil {
			return nil
		}
		n++
		if dry {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return statefs.AtomicWrite(target, b)
	})
	return n, err
}
