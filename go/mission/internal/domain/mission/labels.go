package mission

import (
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type Labels map[string]string

func (l *Labels) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.SequenceNode {
		var m map[string]string
		if e := n.Decode(&m); e != nil {
			return e
		}
		*l = m
		return nil
	}
	var pairs []string
	if e := n.Decode(&pairs); e != nil {
		return e
	}
	*l = Labels{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if k = strings.TrimSpace(k); !ok || k == "" {
			return Problem("invalid_label", "label %q is not key=value", p)
		}
		(*l)[k] = strings.TrimSpace(v)
	}
	return nil
}

func count(v string) (int, bool) {
	n, e := strconv.Atoi(v)
	return n, e == nil && n > 0
}

func (m Mission) AttemptBudget(step string) int {
	for _, st := range m.Steps {
		if n, ok := count(st.Labels["attempts"]); ok && st.ID == step {
			return n
		}
	}
	if n, ok := count(m.Labels["attempts"]); ok {
		return n
	}
	return 3
}

func (m Mission) SortieBudget() int {
	if n, ok := count(m.Labels["sorties"]); ok {
		return n
	}
	return 3
}

func (m Mission) UpdateEvery() time.Duration {
	if d, e := time.ParseDuration(m.Labels["update_every"]); e == nil && d > 0 {
		return d
	}
	return 5 * time.Minute
}

const (
	DefaultCheckEvery = 30 * time.Minute
	minCheckEvery     = 5 * time.Minute
)

func ParseCheckEvery(v string) (time.Duration, error) {
	if v == "off" {
		return 0, nil
	}
	d, e := time.ParseDuration(v)
	if e != nil || d < minCheckEvery {
		return 0, Problem("invalid_label", "check_every %q must be off or a duration of at least 5m, such as 15m", v)
	}
	return d, nil
}

func (r Record) CheckEvery(standard time.Duration) time.Duration {
	set := r.Mission.Labels["check_every"]
	if r.State.Status == StatusParked && r.State.Parked != nil && r.State.Parked.CheckEvery != "" {
		set = r.State.Parked.CheckEvery
	}
	if d, e := ParseCheckEvery(set); e == nil {
		return d
	}
	return standard
}

func CheckHarness(role Role, harness string) error {
	switch {
	case harness == "pi", (harness == "claude" || harness == "codex" || harness == "agy") && role == RoleTrooper:
		return nil
	case harness == "claude", harness == "codex", harness == "agy":
		return Problem("invalid_label", "harness %s runs troopers only; a %s runs on pi", harness, role)
	}
	return Problem("invalid_label", "harness %q is not supported; use pi, or claude, codex or agy for a trooper", harness)
}

func validLabels(l Labels, role Role, harnessKey string) error {
	if h, ok := l[harnessKey]; ok {
		if e := CheckHarness(role, h); e != nil {
			return e
		}
	}
	for _, k := range []string{"attempts", "sorties"} {
		if v, ok := l[k]; ok {
			if _, ok := count(v); !ok {
				return Problem("invalid_label", "label %s=%s must be a whole number above zero", k, v)
			}
		}
	}
	if v, ok := l["update_every"]; ok {
		if d, e := time.ParseDuration(v); e != nil || d <= 0 {
			return Problem("invalid_label", "label update_every=%s must be a duration such as 5m", v)
		}
	}
	if v, ok := l["check_every"]; ok {
		if _, e := ParseCheckEvery(v); e != nil {
			return e
		}
	}
	return nil
}
