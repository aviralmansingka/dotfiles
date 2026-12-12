package board

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
)

func TestBoardWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		check := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		root := t.TempDir()
		vault, err := vaultfs.Open(root, vaultfs.WithLockDir(t.TempDir()))
		check(err)
		_, err = vault.AddRepo("demo", t.TempDir(), "")
		check(err)
		_, err = vault.Create(mission.Mission{Repo: "demo", Slug: "first"})
		check(err)
		dir, err := vault.Dir("demo/first")
		check(err)
		check(os.WriteFile(filepath.Join(dir, ".step-edit.yml"), nil, 0600))
		journal := filepath.Join(dir, "journal.jsonl")
		check(os.WriteFile(journal, []byte("{}\n"), 0600))
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		bus, err := sqlitebus.Open(ctx, filepath.Join(root, "bus.db"))
		check(err)
		defer bus.Close()
		check(bus.Beat(ctx, "first", time.Now()))
		check(bus.Beat(ctx, "second", time.Now().Add(time.Hour)))
		src := &Source{Vault: vault, Bus: bus}
		before := boardFiles(t, root)
		version, err := src.Wait(ctx, 0)
		check(err)
		if version <= 0 || !maps.Equal(before, boardFiles(t, root)) {
			t.Fatal("initial wait did not return a read-only cursor")
		}
		wake := func(change func()) {
			t.Helper()
			start := time.Now()
			done := make(chan struct{})
			var next int64
			go func() {
				next, err = src.Wait(ctx, version)
				close(done)
			}()
			synctest.Wait()
			if !maps.Equal(before, boardFiles(t, root)) {
				t.Fatal("idle wait modified the vault or bus")
			}
			change()
			before = boardFiles(t, root)
			<-done
			check(err)
			if next <= version || time.Since(start) != time.Second {
				t.Fatalf("cursor %d -> %d after %s", version, next, time.Since(start))
			}
			if !maps.Equal(before, boardFiles(t, root)) {
				t.Fatal("wait modified the vault or bus")
			}
			version = next
		}
		wake(func() {
			f, err := os.OpenFile(journal, os.O_APPEND|os.O_WRONLY, 0)
			check(err)
			_, err = f.WriteString("{}\n")
			check(err)
			check(f.Close())
		})
		wake(func() { check(bus.Beat(ctx, "first", time.Now())) })
		wake(func() {
			_, err := vault.Create(mission.Mission{Repo: "demo", Slug: "third"})
			check(err)
		})
		if got, err := src.Wait(ctx, 0); err != nil || got != version {
			t.Fatalf("stale cursor: got %d, %v; want %d", got, err, version)
		}
		start := time.Now()
		const idle = 2500 * time.Millisecond
		time.AfterFunc(idle, cancel)
		if _, err := src.Wait(ctx, version); err != context.Canceled || time.Since(start) != idle {
			t.Fatalf("idle wait: %v after %s", err, time.Since(start))
		}
		if !maps.Equal(before, boardFiles(t, root)) {
			t.Fatal("canceled wait modified the vault or bus")
		}
	})
}

func boardFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, "-shm") {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
