package holotable

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
	// Folded lists the channel tree paths shown folded, in path order.
	Folded []string `json:"folded"`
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

// saveActorState rewrites actor's entry and keeps every other actor and any
// unknown key in that entry. The file is replaced atomically.
func saveActorState(path, actor string, st actorState) error {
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
