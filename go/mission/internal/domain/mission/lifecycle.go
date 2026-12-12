package mission

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const StateSchema = 3

const StepMerged = "merged"

func (ss StepState) Passed() bool {
	return ss.Status == "passed" || ss.Status == StepMerged
}

const (
	StatusReady     = "ready"
	StatusRunning   = "running"
	StatusWaiting   = "waiting"
	StatusStopped   = "stopped"
	StatusRetrying  = "retrying"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCanceled  = "canceled"
)

var Statuses = []string{StatusReady, StatusRunning, StatusWaiting, StatusStopped, StatusRetrying, StatusSucceeded, StatusFailed, StatusCanceled}

const (
	SortieStart         = "start"
	SortieAutomatic     = "automatic"
	SortieReopenCurrent = "reopen-current"
	SortieReopenScratch = "reopen-scratch"
)

type Sortie struct {
	Number  int    `yaml:"number" json:"number"`
	Captain string `yaml:"captain,omitempty" json:"captain,omitempty"`
	Started string `yaml:"started_at,omitempty" json:"started_at,omitempty"`
	Ended   string `yaml:"ended_at,omitempty" json:"ended_at,omitempty"`
	Outcome string `yaml:"outcome,omitempty" json:"outcome,omitempty"`
	How     string `yaml:"began" json:"began"`
	Branch  string `yaml:"branch" json:"branch"`
	Machine string `yaml:"machine,omitempty" json:"machine,omitempty"`
	Session string `yaml:"session_file,omitempty" json:"session_file,omitempty"`
	Seat    *Seat  `yaml:"seat,omitempty" json:"seat,omitempty"`
}

type Move struct {
	Event   string
	Step    string
	Scratch bool
	Captain string
	Base    string
	Note    string
	At      string
}

type Row struct{ From, Event, To, When string }

var Transitions = []Row{
	{StatusReady, "start", StatusRunning, "the general starts sortie 1"},
	{StatusRunning, "claim", StatusRunning, "a ready step has attempts left this sortie"},
	{StatusWaiting, "claim", StatusRunning, "a ready step does not depend on the pending checkpoint"},
	{StatusRunning, "complete", StatusWaiting, "a checkpoint after the step is now pending"},
	{StatusRunning, "complete", StatusRunning, "the step merged and steps remain"},
	{StatusRunning, "complete", StatusSucceeded, "the last step merged with no checkpoint after it"},
	{StatusRunning, "fail", StatusRunning, "the step has attempts left"},
	{StatusRunning, "fail", StatusRetrying, "the step failed its last attempt and sorties remain"},
	{StatusRunning, "fail", StatusFailed, "the step failed its last attempt and no sorties remain"},
	{StatusRunning, "question", StatusWaiting, "the crew asks the general"},
	{StatusWaiting, "answer", StatusRunning, "the general answers the question"},
	{StatusWaiting, "accept", StatusRunning, "the general accepts the checkpoint and steps remain"},
	{StatusWaiting, "accept", StatusWaiting, "another checkpoint is still pending"},
	{StatusWaiting, "accept", StatusSucceeded, "the general accepts the checkpoint after the last step"},
	{StatusWaiting, "retry", StatusRunning, "the pending checkpoint's step has attempts left"},
	{StatusRunning, "retry", StatusRunning, "the unmerged step has attempts left"},
	{StatusRunning, "stop", StatusStopped, "the general stops a running mission"},
	{StatusWaiting, "stop", StatusStopped, "the general stops a waiting mission"},
	{StatusStopped, "resume", StatusRunning, "the mission was running before stop"},
	{StatusStopped, "resume", StatusWaiting, "the mission was waiting before stop"},
	{StatusRetrying, "seat", StatusRunning, "a captain is seated for the next sortie"},
	{StatusFailed, "reopen", StatusRunning, "the general reopens, from the current branch or from scratch"},
	{StatusCanceled, "reopen", StatusRunning, "the general reopens, from the current branch or from scratch"},
	{StatusReady, "cancel", StatusCanceled, "the general cancels"},
	{StatusRunning, "cancel", StatusCanceled, "the general cancels"},
	{StatusWaiting, "cancel", StatusCanceled, "the general cancels"},
	{StatusStopped, "cancel", StatusCanceled, "the general cancels"},
	{StatusRetrying, "cancel", StatusCanceled, "the general cancels"},
}

var Events = []string{"start", "claim", "complete", "fail", "question", "answer", "accept", "retry", "stop", "resume", "seat", "reopen", "cancel"}

type Role string

const (
	RoleGeneral   Role = "general"
	RoleCommander Role = "commander"
	RoleCaptain   Role = "captain"
	RoleTrooper   Role = "trooper"
	RoleScout     Role = "scout"
	RoleJudge     Role = "judge"
)

type Action string

var Permissions = map[Action][]Role{
	"define":   {RoleGeneral, RoleCommander},
	"edit":     {RoleGeneral, RoleCommander},
	"start":    {RoleGeneral},
	"stop":     {RoleGeneral},
	"resume":   {RoleGeneral},
	"reopen":   {RoleGeneral},
	"cancel":   {RoleGeneral},
	"accept":   {RoleGeneral},
	"answer":   {RoleGeneral},
	"retry":    {RoleGeneral, RoleCommander, RoleCaptain},
	"claim":    {RoleCaptain, RoleTrooper},
	"complete": {RoleCaptain, RoleTrooper, RoleScout, RoleJudge},
	"fail":     {RoleCaptain, RoleTrooper, RoleScout, RoleJudge},
	"post":     {RoleCaptain, RoleTrooper, RoleScout, RoleJudge},
}

var eventActions = map[string]Action{"question": "post", "seat": "claim"}

func ActionFor(event string) Action {
	if a, ok := eventActions[event]; ok {
		return a
	}
	return Action(event)
}

func Who(a Action) string {
	roles := Permissions[a]
	names := make([]string, len(roles))
	for i, r := range roles {
		names[i] = string(r)
	}
	switch len(names) {
	case 0:
		return "nobody"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

var crewName = regexp.MustCompile(`^captain-([a-z0-9-]+)$|^(trooper|scout|judge)-([a-z0-9-]+)-[0-9]+$`)

func RoleOf(actor string) (Role, error) {
	switch actor {
	case "", "general":
		return RoleGeneral, nil
	case "commander":
		return RoleCommander, nil
	}
	if p := crewName.FindStringSubmatch(actor); p != nil {
		if p[1] != "" && ValidSlug(p[1]) {
			return RoleCaptain, nil
		}
		if p[2] != "" && ValidSlug(p[3]) {
			return Role(p[2]), nil
		}
	}
	return "", Problem("unknown_actor", "%q is no role; act as general, commander, captain-<slug>, trooper-<slug>-<n>, scout-<slug>-<n> or judge-<slug>-<n>", actor)
}

func Allow(actor string, a Action) error {
	role, e := RoleOf(actor)
	if e != nil {
		return e
	}
	if !slices.Contains(Permissions[a], role) {
		return Problem("forbidden", "%s may not %s; %s may", actor, a, Who(a))
	}
	return nil
}

func Transition(r Record, mv Move, actor string) (State, error) {
	if _, e := RoleOf(actor); e != nil {
		return State{}, e
	}
	var from []string
	listed := false
	for _, row := range Transitions {
		if row.Event == mv.Event {
			listed = listed || row.From == r.State.Status
			if !slices.Contains(from, row.From) {
				from = append(from, row.From)
			}
		}
	}
	if !listed {
		return State{}, Problem("invalid_move", "cannot %s a %s mission; %s may %s a mission that is %s", mv.Event, r.State.Status, Who(ActionFor(mv.Event)), mv.Event, orList(from))
	}
	if e := Allow(actor, ActionFor(mv.Event)); e != nil {
		return State{}, e
	}
	s := r.State
	s.Steps, s.Checkpoints, s.Sorties = maps.Clone(s.Steps), maps.Clone(s.Checkpoints), slices.Clone(s.Sorties)
	if s.Steps == nil {
		s.Steps = map[string]StepState{}
	}
	if s.Checkpoints == nil {
		s.Checkpoints = map[string]CheckState{}
	}
	to, e := move(r.Mission, &s, mv)
	if e != nil {
		return State{}, e
	}
	if rowWhen(r.State.Status, mv.Event, to) == "" {
		return State{}, Problem("invalid_move", "%s from %s would end %s, which the table does not allow", mv.Event, r.State.Status, to)
	}
	s.Status = to
	return s, nil
}

func rowWhen(from, event, to string) string {
	for _, row := range Transitions {
		if row.From == from && row.Event == event && row.To == to {
			return row.When
		}
	}
	return ""
}

func orList(s []string) string {
	if len(s) == 0 {
		return "never (no such move)"
	}
	if len(s) == 1 {
		return s[0]
	}
	return strings.Join(s[:len(s)-1], ", ") + " or " + s[len(s)-1]
}

func move(m Mission, s *State, mv Move) (string, error) {
	switch mv.Event {
	case "start":
		openSortie(m, s, SortieStart, MissionBranch(m.Slug), mv)
		return StatusRunning, nil
	case "claim":
		if s.Status == StatusWaiting && (s.Pending == "" || s.Question != "") {
			return "", Problem("invalid_move", "the mission is waiting for an answer")
		}
		id := mv.Step
		if !Ready(m, *s)[id] {
			return "", Problem("invalid_move", "%s is not ready", id)
		}
		ss := s.Steps[id]
		if ss.Attempts >= m.AttemptBudget(id) {
			return "", Problem("invalid_move", "%s has used its %d attempts this sortie", id, ss.Attempts)
		}
		ss.Status, ss.Attempts, ss.Base = "running", ss.Attempts+1, mv.Base
		s.Steps[id], s.Current = ss, id
		return StatusRunning, nil
	case "complete", "fail":
		ss, ok := s.Steps[mv.Step]
		if !ok || ss.Status != "running" {
			return "", Problem("invalid_move", "%s %s: the step is not running", mv.Event, mv.Step)
		}
		if mv.Event == "fail" {
			return failStep(m, s, mv, ss), nil
		}
		ss.Status = StepMerged
		if cp := checkpointAfter(m, mv.Step); cp != "" {
			ss.Status = "passed"
			s.Checkpoints[cp] = CheckState{Status: "pending"}
			s.Pending = cp
		}
		s.Steps[mv.Step] = ss
		return settle(m, s, mv), nil
	case "question":
		s.Question = mv.Note
		if s.Question == "" {
			s.Question = "question"
		}
		return StatusWaiting, nil
	case "answer":
		if s.Question == "" {
			return "", Problem("invalid_move", "no question is waiting for an answer")
		}
		s.Question = ""
		return StatusRunning, nil
	case "accept":
		if s.Pending == "" {
			return "", Problem("invalid_move", "no checkpoint is pending")
		}
		id := stepBefore(m, s.Pending)
		ss := s.Steps[id]
		ss.Status = StepMerged
		s.Steps[id] = ss
		cs := s.Checkpoints[s.Pending]
		cs.Status = "accepted"
		s.Checkpoints[s.Pending], s.Pending = cs, ""
		return settle(m, s, mv), nil
	case "retry":
		id := mv.Step
		if id == "" {
			id = stepBefore(m, s.Pending)
		}
		ss, ok := s.Steps[id]
		if !ok || ss.Status == StepMerged {
			return "", Problem("step_blocked", "%s cannot be retried", id)
		}
		if ss.Attempts >= m.AttemptBudget(id) {
			return "", Problem("attempts_spent", "%s has no attempts left this sortie", id)
		}
		ss.Status, ss.Evidence = "pending", ""
		s.Steps[id] = ss
		if !Ready(m, *s)[id] {
			return "", Problem("step_blocked", "%s is waiting on dependencies", id)
		}
		if cp := checkpointAfter(m, id); cp != "" {
			s.Checkpoints[cp] = CheckState{Status: "not_reached"}
			if s.Pending == cp {
				s.Pending = ""
			}
		}
		return StatusRunning, nil
	case "stop":
		s.Stopped = s.Status
		return StatusStopped, nil
	case "resume":
		to := s.Stopped
		if to == "" {
			to = StatusRunning
		}
		s.Stopped = ""
		return to, nil
	case "seat":
		freshSortie(m, s, false)
		openSortie(m, s, SortieAutomatic, branch(m, *s), mv)
		return StatusRunning, nil
	case "reopen":
		how, b := SortieReopenCurrent, branch(m, *s)
		if mv.Scratch {
			how, b = SortieReopenScratch, fmt.Sprintf("%s-sortie-%d", MissionBranch(m.Slug), s.Sortie+1)
		}
		freshSortie(m, s, mv.Scratch)
		s.Question, s.Stopped = "", ""
		openSortie(m, s, how, b, mv)
		return StatusRunning, nil
	case "cancel":
		closeSortie(s, StatusCanceled, mv.At)
		s.Stopped = ""
		return StatusCanceled, nil
	}
	return "", Problem("invalid_move", "%s is no mission move", mv.Event)
}

func failStep(m Mission, s *State, mv Move, ss StepState) string {
	if ss.Attempts < m.AttemptBudget(mv.Step) {
		ss.Status = "pending"
		s.Steps[mv.Step] = ss
		return StatusRunning
	}
	ss.Status = "failed"
	s.Steps[mv.Step] = ss
	closeSortie(s, StatusFailed, mv.At)
	if sortiesUsed(*s) < m.SortieBudget() {
		return StatusRetrying
	}
	return StatusFailed
}

func settle(m Mission, s *State, mv Move) string {
	for _, cp := range m.Checkpoints {
		if s.Checkpoints[cp.ID].Status == "pending" {
			s.Pending, s.Current = cp.ID, cp.After
			return StatusWaiting
		}
	}
	if _, e := nextUnmerged(m, *s); e == nil {
		return StatusRunning
	}
	closeSortie(s, StatusSucceeded, mv.At)
	s.Current = ""
	return StatusSucceeded
}

func Merged(_ Mission, s State, step string) bool {
	return s.Steps[step].Status == StepMerged
}

func nextUnmerged(m Mission, s State) (string, error) {
	for _, st := range m.Steps {
		if !Merged(m, s, st.ID) {
			return st.ID, nil
		}
	}
	return "", Problem("invalid_move", "every step has merged")
}

func checkpointAfter(m Mission, step string) string {
	for _, c := range m.Checkpoints {
		if c.After == step {
			return c.ID
		}
	}
	return ""
}

func stepBefore(m Mission, checkpoint string) string {
	for _, c := range m.Checkpoints {
		if c.ID == checkpoint {
			return c.After
		}
	}
	return ""
}

func freshSortie(m Mission, s *State, scratch bool) {
	for _, st := range m.Steps {
		ss := s.Steps[st.ID]
		if scratch || !Merged(m, *s, st.ID) {
			ss.Status, ss.Base = "pending", ""
			if cp := checkpointAfter(m, st.ID); cp != "" {
				s.Checkpoints[cp] = CheckState{Status: "not_reached"}
			}
		}
		ss.Attempts = 0
		s.Steps[st.ID] = ss
	}
	s.Pending, s.Current = "", ""
}

func branch(m Mission, s State) string {
	if len(s.Sorties) > 0 {
		return s.Sorties[len(s.Sorties)-1].Branch
	}
	return MissionBranch(m.Slug)
}

func openSortie(m Mission, s *State, how, branch string, mv Move) {
	s.Sortie++
	s.Sorties = append(s.Sorties, Sortie{Number: s.Sortie, Captain: mv.Captain, Started: mv.At, How: how, Branch: branch})
}

func closeSortie(s *State, outcome, at string) {
	if n := len(s.Sorties); n > 0 && s.Sorties[n-1].Outcome == "" {
		s.Sorties[n-1].Outcome, s.Sorties[n-1].Ended = outcome, at
	}
}

func sortiesUsed(s State) int {
	n := 0
	for i := len(s.Sorties) - 1; i >= 0; i-- {
		n++
		if s.Sorties[i].How != SortieAutomatic {
			break
		}
	}
	return n
}

func MigrateState(m Mission, s *State) {
	if s.Schema >= StateSchema {
		return
	}
	for id, ss := range s.Steps {
		cp := checkpointAfter(m, id)
		if ss.Status == "passed" && (cp == "" || s.Checkpoints[cp].Status == "accepted") {
			ss.Status = StepMerged
			s.Steps[id] = ss
		}
	}
	if s.Schema >= 2 {
		return
	}
	switch s.Status {
	case "review":
		s.Status = StatusWaiting
	case "done":
		s.Status = StatusSucceeded
	case "closed":
		s.Status = StatusSucceeded
		for _, st := range m.Steps {
			if !s.Steps[st.ID].Passed() {
				s.Status = StatusCanceled
			}
		}
	}
	if s.Status != StatusReady && s.Sortie == 0 {
		so := Sortie{Number: 1, How: SortieStart, Branch: MissionBranch(m.Slug)}
		if s.Status == StatusSucceeded || s.Status == StatusFailed || s.Status == StatusCanceled {
			so.Outcome, so.Ended = s.Status, s.ClosedAt
		}
		s.Sortie, s.Sorties = 1, []Sortie{so}
	}
}

func DeprecationWarnings(m Mission) []string {
	var out []string
	for i, st := range m.Steps {
		id := st.ID
		if id == "" {
			id = fmt.Sprintf("S%02d", i+1)
		}
		if st.Agent != "" && st.Agent != "any" {
			out = append(out, fmt.Sprintf("%s sets agent %q, which is deprecated: use labels harness and model", id, st.Agent))
		}
		if st.Output != "" {
			out = append(out, fmt.Sprintf("%s sets output %q, which is deprecated: the step briefing is the output", id, st.Output))
		}
	}
	return out
}
