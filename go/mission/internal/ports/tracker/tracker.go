package tracker

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

type Tracker interface {
	mission.Reader
	Mirror
}

type Mirror interface {
	Sync(Record, Event) (*mission.Ticket, error)
}

type Record struct {
	Handle, Title, Goal, Body, State, SpecHash string
	Labels                                     mission.Labels
	Steps                                      []Step
	Checkpoints                                []Checkpoint
	Comments                                   []Comment
	Ticket                                     *mission.Ticket
}

type Step struct {
	ID, Title, State, Instructions, Acceptance, Output string
	Needs, Checks                                      []string
	Labels                                             mission.Labels
}

type Checkpoint struct{ ID, After, Question, State string }
type Comment struct{ Actor, Body string }

type Event struct {
	ID, Kind, Step, Actor, Harness, Model, Machine string
	Briefing, Commit, Excerpt                      string
	Checkpoint, Decision, Note, EvidenceHash       string
	Results                                        []mission.CheckResult
	Evidence                                       []mission.Evidence
}

func Project(r mission.Record) Record {
	m, s := r.Mission, r.State
	labels := mission.Labels{"update_every": "5m"}
	maps.Copy(labels, m.Labels)
	out := Record{Handle: r.Handle, Title: m.Title, Goal: m.Goal, Body: strings.TrimSpace(m.Body), State: s.Status, SpecHash: s.SpecHash, Labels: labels, Ticket: s.Ticket}
	if n := len(s.Sorties); n > 0 {
		labels["captain"] = s.Sorties[n-1].Captain
	}
	current := s.Current
	if current == "" {
		if st, err := mission.NextStep(m, s); err == nil {
			current = st.ID
		}
	}
	labels["current_step"] = current
	step := current
	if step == "" && len(s.Attempts) > 0 {
		step = s.Attempts[len(s.Attempts)-1].Step
	}
	labels["retry"] = fmt.Sprintf("%d of %d", s.Steps[step].Attempts, m.AttemptBudget(step))
	counts := map[string]int{}
	total := 0
	for _, a := range s.Attempts {
		if a.Status == "succeeded" || a.Status == "failed" {
			labels["last_result"] = a.Step + " " + a.Status
		}
		count := len(Evidence(a))
		counts[a.Step] += count
		total += count
	}
	labels["evidence_count"] = strconv.Itoa(total)
	for _, st := range m.Steps {
		l := mission.Labels{"role": "trooper", "harness": "pi"}
		maps.Copy(l, st.Labels)
		l["evidence_count"] = strconv.Itoa(counts[st.ID])
		out.Steps = append(out.Steps, Step{ID: st.ID, Title: st.Title, State: s.Steps[st.ID].Status, Instructions: st.Instructions, Acceptance: st.Acceptance, Output: st.Output, Needs: slices.Clone(st.Needs), Checks: mission.StepChecks(st), Labels: l})
	}
	for _, cp := range m.Checkpoints {
		out.Checkpoints = append(out.Checkpoints, Checkpoint{cp.ID, cp.After, cp.Question, s.Checkpoints[cp.ID].Status})
	}
	for _, d := range s.Decisions {
		out.Comments = append(out.Comments, Comment{Actor: d.Actor, Body: d.Note})
	}
	return out
}

func Evidence(a mission.Attempt) []mission.Evidence {
	var files []mission.Evidence
	if a.ArtifactHash != "" {
		files = append(files, mission.Evidence{Path: a.Artifact, Hash: a.ArtifactHash})
	}
	files = append(files, a.Evidence...)
	for _, p := range a.Progress {
		files = append(files, p.Evidence...)
	}
	return files
}
