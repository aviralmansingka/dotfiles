package mission

import (
	"slices"
	"strings"
)

type Needs []string

func (n Needs) IsZero() bool { return n == nil }

func (m Mission) StepNeeds(i int) []string {
	if needs := m.Steps[i].Needs; needs != nil {
		return needs
	}
	if i == 0 {
		return nil
	}
	return []string{m.Steps[i-1].ID}
}

func (m Mission) Branching() bool {
	return slices.ContainsFunc(m.Steps, func(st Step) bool { return st.Needs != nil })
}

func (m Mission) Unmet(s State, step string) []string {
	i, e := m.StepIndex(step)
	if e != nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(m.StepNeeds(i)), func(need string) bool { return Merged(m, s, need) })
}

func (m Mission) upstream(step string) map[string]bool {
	found := map[string]bool{}
	var visit func(string)
	visit = func(id string) {
		i, e := m.StepIndex(id)
		if e != nil {
			return
		}
		for _, need := range m.StepNeeds(i) {
			if !found[need] {
				found[need] = true
				visit(need)
			}
		}
	}
	visit(step)
	return found
}

func (m Mission) validNeeds() error {
	for i, st := range m.Steps {
		seen := map[string]bool{}
		for _, need := range m.StepNeeds(i) {
			if need == st.ID {
				return Problem("self_need", "%s cannot need itself", st.ID)
			}
			if _, e := m.StepIndex(need); e != nil {
				return Problem("unknown_need", "%s needs %s, which is not a step of this mission", st.ID, need)
			}
			if seen[need] {
				return Problem("invalid_step", "%s needs %s twice", st.ID, need)
			}
			seen[need] = true
		}
	}
	for _, st := range m.Steps {
		if up := m.upstream(st.ID); up[st.ID] {
			var cycle []string
			for _, other := range m.Steps {
				if up[other.ID] && m.upstream(other.ID)[st.ID] {
					cycle = append(cycle, other.ID)
				}
			}
			return Problem("needs_cycle", "%s need each other; no step of the cycle could start", strings.Join(cycle, ", "))
		}
	}
	return nil
}

func Ready(m Mission, s State, step string) bool {
	ss, ok := s.Steps[step]
	if !ok || ss.Status != StepPending && ss.Status != StepNeedsChanges {
		return false
	}
	return s.Claim(step) == nil && len(m.Unmet(s, step)) == 0
}

func ReadySteps(m Mission, s State) []Step {
	var out []Step
	for _, st := range m.Steps {
		if Ready(m, s, st.ID) {
			out = append(out, st)
		}
	}
	return out
}

func (s State) Holds(a Attempt) bool { return Active(a) && s.Steps[a.Step].Attempt == a.ID }

func (s *State) Claim(step string) *Attempt {
	id := s.Steps[step].Attempt
	if step == "" {
		id = s.Active
	}
	if a, e := FindAttempt(s, id); e == nil && s.Holds(*a) {
		return a
	}
	return nil
}

func (s *State) Held() []*Attempt {
	var out []*Attempt
	for i := range s.Attempts {
		if s.Holds(s.Attempts[i]) {
			out = append(out, &s.Attempts[i])
		}
	}
	return out
}
