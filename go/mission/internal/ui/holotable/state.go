package holotable

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// StateEnv names the environment variable that overrides the state file path.
// Tests and the demo point it at a temporary file.
const StateEnv = "MISSION_HOLOTABLE_STATE"

// StatePath is where holotable keeps per-actor UI state: $MISSION_HOLOTABLE_STATE,
// else $XDG_STATE_HOME/mission/holotable.json, else
// ~/.local/state/mission/holotable.json, beside the default bus store.
func StatePath() (string, error) {
	if p := os.Getenv(StateEnv); p != "" {
		return p, nil
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "mission", "holotable.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("holotable state: %w", err)
	}
	return filepath.Join(home, ".local", "state", "mission", "holotable.json"), nil
}

// actorState is one actor's saved UI state. Later steps add fields here.
type actorState struct {
	// Folded lists the folded sidebar sections by key ("#channels" or
	// "m/<repo>"), in order.
	Folded []string `json:"folded"`
	// Last is the channel the actor last opened, which the next start opens.
	Last string `json:"last,omitempty"`
	// View is the kind of view last opened (inbox, threads, tasks or
	// channel), which the next start opens.
	View          string               `json:"view,omitempty"`
	Notifications notificationSettings `json:"notifications,omitempty"`
	// Animations false makes every transition instant, as MotionEnv=off does.
	Animations *bool `json:"animations,omitempty"`
}

// stateFile is the whole file: one entry per actor, so profiles sharing a
// machine keep separate fold state. Keys this build does not know are kept.
type stateFile struct {
	Version int                        `json:"version"`
	Actors  map[string]json.RawMessage `json:"actors"`
}

func readStateFile(path string) (stateFile, error) {
	f := stateFile{Version: 1, Actors: map[string]json.RawMessage{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("holotable state: %w", err)
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("holotable state %s: %w", path, err)
	}
	if f.Actors == nil {
		f.Actors = map[string]json.RawMessage{}
	}
	return f, nil
}

// loadActorState reads actor's state; a missing file or entry is empty state.
func loadActorState(path, actor string) (actorState, error) {
	var st actorState
	f, err := readStateFile(path)
	if err != nil {
		return st, err
	}
	if raw, ok := f.Actors[actor]; ok {
		if err := json.Unmarshal(raw, &st); err != nil {
			return st, fmt.Errorf("holotable state %s: actor %s: %w", path, actor, err)
		}
	}
	return st, nil
}

// Lock timing for the state file: how long a writer waits for the lock, and
// when a leftover lock from a crashed writer is taken over.
const (
	lockWait  = 2 * time.Second
	lockStale = 10 * time.Second
)

// lockState takes path's lock file, created with O_EXCL, retrying briefly.
// A lock older than lockStale is a crashed writer's and is removed.
func lockState(path string) (unlock func(), err error) {
	lock := path + ".lock"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("holotable state: %w", err)
	}
	deadline := time.Now().Add(lockWait)
	for {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(lock) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("holotable state lock: %w", err)
		}
		if info, err := os.Stat(lock); err == nil && time.Since(info.ModTime()) > lockStale {
			os.Remove(lock)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("holotable state: %s is held by another writer", lock)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// saveActorState rewrites actor's entry and keeps every other actor and any
// unknown key in that entry. It reads, merges, and atomically replaces the
// file under a lock, so concurrent writers never lose each other's update.
func saveActorState(path, actor string, st actorState) error {
	unlock, err := lockState(path)
	if err != nil {
		return err
	}
	defer unlock()
	f, err := readStateFile(path)
	if err != nil {
		return err
	}
	entry := map[string]json.RawMessage{}
	if raw, ok := f.Actors[actor]; ok {
		_ = json.Unmarshal(raw, &entry)
	}
	folded := slices.Clone(st.Folded)
	slices.Sort(folded)
	if folded == nil {
		folded = []string{}
	}
	entry["folded"], _ = json.Marshal(folded)
	if st.Last != "" {
		entry["last"], _ = json.Marshal(st.Last)
	}
	if st.View != "" {
		entry["view"], _ = json.Marshal(st.View)
	}
	f.Actors[actor], _ = json.Marshal(entry)
	f.Version = 1
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("holotable state: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".holotable-*.json")
	if err != nil {
		return fmt.Errorf("holotable state: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return fmt.Errorf("holotable state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("holotable state: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("holotable state: %w", err)
	}
	return nil
}
