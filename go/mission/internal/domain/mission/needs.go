package mission

func (m Mission) dependencyOrder() ([]Step, error) {
	steps := make(map[string]Step, len(m.Steps))
	for i, st := range m.Steps {
		st.Needs = m.stepNeeds(i)
		steps[st.ID] = st
	}
	var order []Step
	visited := map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if done, seen := visited[id]; seen {
			if !done {
				return Problem("needs_cycle", "cycle in needs at %s", id)
			}
			return nil
		}
		visited[id] = false
		for _, need := range steps[id].Needs {
			if need == id {
				return Problem("self_need", "%s cannot need itself", id)
			}
			if _, ok := steps[need]; !ok {
				return Problem("unknown_need", "%s needs unknown step %s", id, need)
			}
			if err := visit(need); err != nil {
				return err
			}
		}
		visited[id] = true
		order = append(order, steps[id])
		return nil
	}
	for _, st := range m.Steps {
		if err := visit(st.ID); err != nil {
			return nil, err
		}
	}
	return order, nil
}

func Ready(m Mission, s State) map[string]bool {
	ready, _ := DependencyState(m, s)
	return ready
}

func DependencyState(m Mission, s State) (ready, blocked map[string]bool) {
	order, err := m.dependencyOrder()
	if err != nil {
		return nil, nil
	}
	blocked = map[string]bool{}
	for _, cp := range m.Checkpoints {
		if s.Checkpoints[cp.ID].Status != "accepted" {
			blocked[cp.After] = true
		}
	}
	ready = map[string]bool{}
	for _, st := range order {
		status := s.Steps[st.ID].Status
		met := true
		for _, need := range st.Needs {
			if blocked[need] {
				met = false
				break
			}
		}
		if met && (status == "pending" || status == "needs_changes" && s.Claim(st.ID) == nil) {
			ready[st.ID] = true
		}
		blocked[st.ID] = blocked[st.ID] || !met || status != StepMerged
	}
	return ready, blocked
}
