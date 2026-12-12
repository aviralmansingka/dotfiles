package main

import (
	"slices"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

func (n stepNode) stateLabel() string {
	switch n.State {
	case mission.StatusWaiting:
		return "Waiting (needs " + strings.Join(n.WaitingOn, ", ") + ")"
	case mission.StatusReady:
		return "Ready"
	case mission.StatusRunning:
		return "Running"
	}
	return n.State
}

func (n stepNode) incoming() string {
	if len(n.Needs) == 0 {
		return ""
	}
	return strings.Join(n.Needs, " + ") + " → "
}

func (g stepGraph) lines() []string {
	labels := make([]string, len(g.Nodes))
	linear := len(g.Nodes) > 0
	for i, n := range g.Nodes {
		labels[i] = n.ID + " " + n.Title + " [" + n.stateLabel() + "]"
		if i > 0 && (len(n.Needs) != 1 || n.Needs[0] != g.Nodes[i-1].ID) {
			linear = false
		}
	}
	if linear {
		return []string{strings.Join(labels, " → ")}
	}
	for i, n := range g.Nodes {
		if len(n.Needs) == 0 {
			continue
		}
		prev := i > 0 && slices.Equal(g.Nodes[i-1].Needs, n.Needs)
		next := i+1 < len(g.Nodes) && slices.Equal(g.Nodes[i+1].Needs, n.Needs)
		parents := strings.Join(n.Needs, " + ")
		fork := ""
		if prev {
			parents = strings.Repeat(" ", len(parents))
			fork = "└"
			if next {
				fork = "├"
			}
		} else if next {
			fork = "┬"
		}
		labels[i] = parents + " " + fork + "→ " + labels[i]
	}
	return labels
}
