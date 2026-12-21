package runrail

import (
	"fmt"
	"time"
)

type Terms interface {
	Open(label, cwd string, at Bounds, focus bool, command []string) (Layer, error)
	SetState(l Layer, state string, focus bool) error
	Focus(l Layer) error
	Type(l Layer, script string) error
	Interrupt(l Layer) error
	Status(l Layer) (Status, error)
	Capture(l Layer) (string, error)
	Close(l Layer) error
	Floats() ([]Layer, error)
}

var _ Terms = Shells{}

type Launcher struct {
	Terms       Terms
	SpecDir     string
	RailCommand func(specPath string) []string
	Sleep       func(time.Duration)
	Now         func() time.Time
}

func (l Launcher) Launch(spec Spec) (string, error) {
	if spec.Rail == 0 {
		spec.Rail = DefaultRail
	}
	if spec.Float == (Bounds{}) {
		spec.Float = DefaultFloat
	}
	if floats, err := l.Terms.Floats(); err == nil {
		for _, f := range floats {
			if f.Label != spec.Label && f.Label != railLabel(spec.Label) {
				continue
			}
			if err := l.Terms.SetState(f, "normal", true); err != nil {
				return "", err
			}
			return spec.Label + " is open again; q in it closes it", nil
		}
	}
	if len(spec.Scripts) == 1 {
		shell, err := l.Terms.Open(spec.Label, spec.Cwd, spec.Float, true, nil)
		if err != nil {
			return "", err
		}
		if err := waitIdle(l.Terms, shell, 5*time.Second, l.Sleep); err != nil {
			return "", err
		}
		if err := l.Terms.Type(shell, spec.Scripts[0]); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s: typed in a shell float", spec.Label), nil
	}
	path, err := WriteSpec(l.SpecDir, spec, l.Now())
	if err != nil {
		return "", err
	}
	if _, err := l.Terms.Open(railLabel(spec.Label), spec.Cwd, spec.railBounds(), true, l.RailCommand(path)); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s: %d commands in a float", spec.Label, len(spec.Scripts)), nil
}

func waitIdle(t Terms, l Layer, within time.Duration, sleep func(time.Duration)) error {
	const step = 100 * time.Millisecond
	for waited := time.Duration(0); ; waited += step {
		if st, err := t.Status(l); err == nil && st.Idle {
			return nil
		}
		if waited >= within {
			return fmt.Errorf("the shell in %s did not reach its prompt within %s", l.Label, within)
		}
		sleep(step)
	}
}
