package runrail

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type Spec struct {
	Label   string   `json:"label"`
	Message int64    `json:"message"`
	Thread  int64    `json:"thread"`
	Channel string   `json:"channel"`
	Cwd     string   `json:"cwd"`
	Shell   string   `json:"shell"`
	Scripts []string `json:"scripts"`
	Place   Place    `json:"place"`
	Float   Bounds   `json:"float"`
	Rail    float64  `json:"rail"`
}

var DefaultFloat = Bounds{X: 0.08, Y: 0.1, W: 0.84, H: 0.78}

const DefaultRail = 0.2

func Label(message int64) string { return fmt.Sprintf("run #%d", message) }

func railLabel(label string) string { return label + " rail" }

func shellLabel(label string, i, n int) string { return fmt.Sprintf("%s %d/%d", label, i+1, n) }

func (s Spec) railBounds() Bounds {
	return Bounds{X: s.Float.X, Y: s.Float.Y, W: s.Float.W * s.Rail, H: s.Float.H}
}

func (s Spec) shellBounds() Bounds {
	if len(s.Scripts) == 1 {
		return s.Float
	}
	w := s.Float.W * s.Rail
	return Bounds{X: s.Float.X + w, Y: s.Float.Y, W: s.Float.W - w, H: s.Float.H}
}

func WriteSpec(dir string, s Spec, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("run-%d-%d.json", s.Message, now.UnixNano()))
	return path, os.WriteFile(path, b, 0o600)
}

func ReadSpec(path string) (Spec, error) {
	var s Spec
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("%s is not a run spec: %w", path, err)
	}
	if len(s.Scripts) == 0 {
		return s, fmt.Errorf("%s names no commands", path)
	}
	return s, nil
}
