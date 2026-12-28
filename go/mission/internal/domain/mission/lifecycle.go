package mission

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const StateSchema = 2

const (
	StatusReady     MissionStatus = "ready"
	StatusRunning   MissionStatus = "running"
	StatusWaiting   MissionStatus = "waiting"
	StatusParked    MissionStatus = "parked"
	StatusMerging   MissionStatus = "merging"
	StatusStopped   MissionStatus = "stopped"
	StatusRetrying  MissionStatus = "retrying"
	StatusSucceeded MissionStatus = "succeeded"
	StatusFailed    MissionStatus = "failed"
	StatusCanceled  MissionStatus = "canceled"
)

var Statuses = []MissionStatus{StatusReady, StatusRunning, StatusWaiting, StatusParked, StatusMerging, StatusStopped, StatusRetrying, StatusSucceeded, StatusFailed, StatusCanceled}

const (
	legacyReview MissionStatus = "review"
	legacyDone   MissionStatus = "done"
	legacyClosed MissionStatus = "closed"
)

const (
	SortieStart         = "start"
	SortieAutomatic     = "automatic"
	SortieReopenCurrent = "reopen-current"
	SortieReopenScratch = "reopen-scratch"
)

type Sortie struct {
	Number  int           `yaml:"number" json:"number"`
	Request int64         `yaml:"request_id,omitempty" json:"request_id,omitempty"`
	Captain string        `yaml:"captain,omitempty" json:"captain,omitempty"`
	Started string        `yaml:"started_at,omitempty" json:"started_at,omitempty"`
	Ended   string        `yaml:"ended_at,omitempty" json:"ended_at,omitempty"`
	Outcome MissionStatus `yaml:"outcome,omitempty" json:"outcome,omitempty"`
	How     string        `yaml:"began" json:"began"`
	Branch  string        `yaml:"branch" json:"branch"`
	Machine string        `yaml:"machine,omitempty" json:"machine,omitempty"`
	Session string        `yaml:"session_file,omitempty" json:"session_file,omitempty"`
	Seat    *Seat         `yaml:"seat,omitempty" json:"seat,omitempty"`
	Revived string        `yaml:"revived_at,omitempty" json:"revived_at,omitempty"`
}

type Move struct {
	Event   string
	Step    string
	Scratch bool
	Captain string
	Base    string
	Note    string
	Target  string
	On      string
	At      string
	Request int64
	Every   string
	Lands   bool
}

type Row struct {
	From  MissionStatus
	Event string
	To    MissionStatus
	When  string
}

var Transitions = []Row{
	{StatusReady, "start", StatusRunning, "the general starts sortie 1"},
	{StatusReady, "start_delegated", StatusRunning, "the commander starts sortie 1 on the general's explicit request"},
	{StatusRunning, "claim", StatusRunning, "a ready step has attempts left this sortie"},
	{StatusWaiting, "claim", StatusRunning, "a ready step does not need the pending checkpoint"},
	{StatusRunning, "complete", StatusWaiting, "a checkpoint after the step is now pending"},
	{StatusRunning, "complete", StatusRunning, "the step merged and steps remain"},
	{StatusRunning, "complete", StatusSucceeded, "the last step merged with no checkpoint after it, and there is no pull request to merge"},
	{StatusRunning, "complete", StatusMerging, "the last step merged with no checkpoint after it, and the mission has a pull request"},
	{StatusRunning, "fail", StatusRunning, "the step has attempts left"},
	{StatusRunning, "fail", StatusRetrying, "the step failed its last attempt and sorties remain"},
	{StatusRunning, "fail", StatusFailed, "the step failed its last attempt and no sorties remain"},
	{StatusRunning, "fail", StatusWaiting, "attempts remain and a checkpoint is still pending"},
	{StatusRunning, "question", StatusWaiting, "the crew asks the general"},
	{StatusMerging, "question", StatusWaiting, "the captain asks the general about the pull request"},
	{StatusWaiting, "answer", StatusRunning, "the general answers the question"},
	{StatusRunning, "answer", StatusRunning, "the general answers a question about the pull request during a fix"},
	{StatusWaiting, "answer", StatusMerging, "the general answers a question about the pull request"},
	{StatusWaiting, "accept", StatusRunning, "the general accepts the checkpoint and steps remain"},
	{StatusRunning, "accept", StatusRunning, "another step is running beside the pending checkpoint"},
	{StatusWaiting, "accept", StatusWaiting, "another checkpoint is still pending"},
	{StatusWaiting, "accept", StatusSucceeded, "the general accepts the checkpoint after the last step, and there is no pull request to merge"},
	{StatusWaiting, "accept", StatusMerging, "the general accepts the checkpoint after the last step, and the mission has a pull request"},
	{StatusMerging, "fix", StatusRunning, "the captain adds a step that fixes what blocks the pull request"},
	{StatusWaiting, "fix", StatusRunning, "the captain fixes the pull request while a question about it waits"},
	{StatusMerging, "merge", StatusSucceeded, "the pull request is merged, or the branch had nothing to merge"},
	{StatusWaiting, "merge", StatusSucceeded, "the pull request is merged while a question about it waits"},
	{StatusParked, "merge", StatusSucceeded, "the pull request is merged while the mission is parked"},
	{StatusWaiting, "retry", StatusRunning, "the pending checkpoint's step has attempts left"},
	{StatusRunning, "retry", StatusRunning, "the unmerged step has attempts left"},
	{StatusRunning, "park", StatusParked, "no checkpoint or question is pending and no run is still working"},
	{StatusWaiting, "park", StatusParked, "no checkpoint or question is pending and no run is still working"},
	{StatusMerging, "park", StatusParked, "the pull request waits for something else"},
	{StatusParked, "unpark", StatusRunning, "what it waits for is settled, or someone sends it on"},
	{StatusParked, "unpark", StatusMerging, "it is sent on, and only the merge is left"},
	{StatusRunning, "stop", StatusStopped, "the general stops a running mission"},
	{StatusWaiting, "stop", StatusStopped, "the general stops a waiting mission"},
	{StatusParked, "stop", StatusStopped, "the general stops a parked mission"},
	{StatusMerging, "stop", StatusStopped, "the general stops a mission whose pull request is open"},
	{StatusStopped, "resume", StatusRunning, "the mission was running before stop"},
	{StatusStopped, "resume", StatusWaiting, "the mission was waiting before stop"},
	{StatusStopped, "resume", StatusParked, "the mission was parked before stop"},
	{StatusStopped, "resume", StatusMerging, "the mission was merging before stop"},
	{StatusRetrying, "seat", StatusRunning, "a captain is seated for the next sortie"},
	{StatusFailed, "reopen", StatusRunning, "the general reopens, from the current branch or from scratch"},
	{StatusCanceled, "reopen", StatusRunning, "the general reopens, from the current branch or from scratch"},
	{StatusCanceled, "reopen", StatusMerging, "the general reopens from the current branch, and only the merge is left"},
	{StatusReady, "cancel", StatusCanceled, "the general cancels"},
	{StatusRunning, "cancel", StatusCanceled, "the general cancels"},
	{StatusWaiting, "cancel", StatusCanceled, "the general cancels"},
	{StatusParked, "cancel", StatusCanceled, "the general cancels"},
	{StatusMerging, "cancel", StatusCanceled, "the general cancels"},
	{StatusStopped, "cancel", StatusCanceled, "the general cancels"},
	{StatusRetrying, "cancel", StatusCanceled, "the general cancels"},
	{StatusReady, "close", StatusSucceeded, "the general closes the issue as completed"},
	{StatusRunning, "close", StatusSucceeded, "the general closes the issue as completed"},
	{StatusWaiting, "close", StatusSucceeded, "the general closes the issue as completed"},
	{StatusParked, "close", StatusSucceeded, "the general closes the issue as completed"},
	{StatusMerging, "close", StatusSucceeded, "the general closes the issue as completed"},
	{StatusStopped, "close", StatusSucceeded, "the general closes the issue as completed"},
	{StatusRetrying, "close", StatusSucceeded, "the general closes the issue as completed"},
}

var Events = []string{"start", "start_delegated", "claim", "complete", "fail", "question", "answer", "accept", "retry", "fix", "merge", "park", "unpark", "stop", "resume", "seat", "reopen", "cancel", "close"}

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
	"define":           {RoleGeneral, RoleCommander},
	"edit":             {RoleGeneral, RoleCommander},
	"start":            {RoleGeneral},
	"start_delegated":  {RoleCommander},
	"answer_delegated": {RoleCommander},
	"accept_delegated": {RoleCommander},
	"retry_delegated":  {RoleCommander},
	"stop_delegated":   {RoleCommander},
	"resume_delegated": {RoleCommander},
	"reopen_delegated": {RoleCommander},
	"unpark_delegated": {RoleCommander},
	"cancel_delegated": {RoleCommander},
	"park":             {RoleGeneral, RoleCaptain},
	"unpark":           {RoleGeneral, RoleCaptain},
	"fix":              {RoleCaptain},
	"stop":             {RoleGeneral},
	"resume":           {RoleGeneral},
	"reopen":           {RoleGeneral},
	"cancel":           {RoleGeneral},
	"close":            {RoleGeneral},
	"accept":           {RoleGeneral},
	"answer":           {RoleGeneral},
	"revive":           {RoleGeneral},
	"import":           {RoleGeneral},
	"retry":            {RoleGeneral, RoleCommander, RoleCaptain},
	"pr":               {RoleGeneral, RoleCommander, RoleCaptain},
	"claim":            {RoleCaptain, RoleTrooper},
	"complete":         {RoleCaptain, RoleTrooper, RoleScout, RoleJudge},
	"fail":             {RoleCaptain, RoleTrooper, RoleScout, RoleJudge},
	"post":             {RoleCaptain, RoleTrooper, RoleScout, RoleJudge},
}

var eventActions = map[string]Action{"question": "post", "seat": "claim", "merge": "close"}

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

func Allows(r Record, event, step string) bool {
	if _, e := Transition(r, Move{Event: event, Step: step}, ""); e != nil {
		return false
	}
	if event == "retry" {
		_, e := r.RetryTarget(step)
		return e == nil
	}
	return true
}

func Transition(r Record, mv Move, actor string) (State, error) {
	if _, e := RoleOf(actor); e != nil {
		return State{}, e
	}
	var from []MissionStatus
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
	to, e := move(r.Mission, &s, mv, actor)
	if e != nil {
		return State{}, e
	}
	if rowWhen(r.State.Status, mv.Event, to) == "" {
		return State{}, Problem("invalid_move", "%s from %s would end %s, which the table does not allow", mv.Event, r.State.Status, to)
	}
	s.Status = to
	return s, nil
}

func rowWhen(from MissionStatus, event string, to MissionStatus) string {
	for _, row := range Transitions {
		if row.From == from && row.Event == event && row.To == to {
			return row.When
		}
	}
	return ""
}

func orList[T ~string](s []T) string {
	if len(s) == 0 {
		return "never (no such move)"
	}
	names := make([]string, len(s))
	for i, v := range s {
		names[i] = string(v)
	}
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

func move(m Mission, s *State, mv Move, actor string) (MissionStatus, error) {
	s.UnparkNote, s.UnparkActor = "", ""
	switch mv.Event {
	case "start", "start_delegated":
		openSortie(m, s, SortieStart, MissionBranch(m.Slug), mv)
		return StatusRunning, nil
	case "claim":
		id := mv.Step
		if s.Question != "" && s.Merge == nil {
			return "", Problem("invalid_move", "claim %s: a question is waiting for an answer", id)
		}
		ss := s.Steps[id]
		if !Ready(m, *s, id) {
			return "", Problem("invalid_move", "claim %s: it is not ready", id)
		}
		if ss.Attempts >= m.AttemptBudget(id) {
			return "", Problem("invalid_move", "%s has used its %d attempts this sortie", id, ss.Attempts)
		}
		ss.Status, ss.Attempts, ss.Base = StepRunning, ss.Attempts+1, mv.Base
		s.Steps[id], s.Current = ss, id
		return StatusRunning, nil
	case "complete", "fail":
		ss, ok := s.Steps[mv.Step]
		if !ok || ss.Status != StepRunning {
			return "", Problem("invalid_move", "%s %s: the step is not running", mv.Event, mv.Step)
		}
		if mv.Event == "fail" {
			return failStep(m, s, mv, ss), nil
		}
		ss.Status = StepPassed
		s.Steps[mv.Step] = ss
		if cp := checkpointAfter(m, mv.Step); cp != "" {
			s.Checkpoints[cp] = CheckState{Status: CheckpointPending}
		}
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
		return s.underway(m), nil
	case "fix":
		if !s.Merging() {
			return "", Problem("invalid_move", "only a mission that waits for its pull request takes a fix")
		}
		return StatusRunning, nil
	case "merge":
		if s.underway(m) != StatusMerging {
			return "", Problem("invalid_move", "the mission has work left before its pull request can end it")
		}
		closeSortie(s, StatusSucceeded, mv.At)
		s.Question, s.Current, s.Parked = "", "", nil
		return StatusSucceeded, nil
	case "accept":
		if s.Pending == "" {
			return "", Problem("invalid_move", "no checkpoint is pending")
		}
		cs := s.Checkpoints[s.Pending]
		cs.Status = CheckpointAccepted
		s.Checkpoints[s.Pending], s.Pending = cs, ""
		return settle(m, s, mv), nil
	case "retry":
		id := cmp.Or(mv.Step, stepBefore(m, s.Pending))
		if id == "" {
			next, e := nextUnmerged(m, *s)
			if e != nil {
				return "", e
			}
			id = next
		}
		ss, ok := s.Steps[id]
		if unmet := m.Unmet(*s, id); !ok || Merged(m, *s, id) || len(unmet) > 0 {
			return "", Problem("step_blocked", "retry %s: it is merged or waits on %s", id, cmp.Or(strings.Join(unmet, ", "), "nothing"))
		}
		if ss.Attempts >= m.AttemptBudget(id) {
			return "", Problem("attempts_spent", "%s has no attempts left this sortie", id)
		}
		ss.Status, ss.Evidence = StepPending, ""
		s.Steps[id] = ss
		if cp := checkpointAfter(m, id); cp != "" {
			s.Checkpoints[cp] = CheckState{Status: CheckpointNotReached}
		}
		s.nextPending()
		return StatusRunning, nil
	case "park":
		target := strings.TrimSpace(cmp.Or(mv.Target, mv.On))
		if target == "" {
			return "", Problem("usage", "park needs something to wait for: --on TARGET")
		}
		if s.Pending != "" || len(s.PendingReviews()) > 0 {
			return "", Problem("invalid_move", "cannot park: a checkpoint is pending")
		}
		if s.Question != "" {
			return "", Problem("invalid_move", "cannot park: a question is waiting for an answer")
		}
		for _, a := range s.Held() {
			if lastReport(*a) != ProgressBlocked {
				return "", Problem("invalid_move", "cannot park: run %s on %s is still working", a.ID, a.Step)
			}
		}
		s.Parked = &Park{Target: target, Note: strings.TrimSpace(mv.Note), Actor: actor, At: cmp.Or(mv.At, Now()), CheckEvery: mv.Every}
		return StatusParked, nil
	case "unpark":
		s.Parked = nil
		s.UnparkNote, s.UnparkActor = strings.TrimSpace(mv.Note), actor
		return s.underway(m), nil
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
		if mv.Scratch {
			s.Merge, s.PullRequest = nil, nil
		}
		openSortie(m, s, how, b, mv)
		return s.underway(m), nil
	case "cancel":
		closeSortie(s, StatusCanceled, mv.At)
		s.Stopped, s.Parked = "", nil
		return StatusCanceled, nil
	case "close":
		closeSortie(s, StatusSucceeded, mv.At)
		s.Stopped, s.Question, s.Pending, s.Current, s.Parked = "", "", "", "", nil
		return StatusSucceeded, nil
	}
	return "", Problem("invalid_move", "%s is no mission move", mv.Event)
}

func failStep(m Mission, s *State, mv Move, ss StepState) MissionStatus {
	if ss.Attempts < m.AttemptBudget(mv.Step) {
		ss.Status = StepPending
		s.Steps[mv.Step] = ss
		if s.Pending != "" && s.Active == "" {
			return StatusWaiting
		}
		return StatusRunning
	}
	ss.Status = StepFailed
	s.Steps[mv.Step] = ss
	closeSortie(s, StatusFailed, mv.At)
	if sortiesUsed(*s) < m.SortieBudget() {
		return StatusRetrying
	}
	return StatusFailed
}

func lastReport(a Attempt) ProgressStatus {
	if n := len(a.Progress); n > 0 {
		return a.Progress[n-1].Status
	}
	if n := len(a.Reports); n > 0 {
		return a.Reports[n-1].Status
	}
	return ProgressWorking
}

func settle(m Mission, s *State, mv Move) MissionStatus {
	s.nextPending()
	for _, ss := range s.Steps {
		if ss.Status == StepRunning {
			return StatusRunning
		}
	}
	if s.Pending != "" {
		return StatusWaiting
	}
	if _, e := nextUnmerged(m, *s); e == nil {
		return StatusRunning
	}
	if mv.Lands || s.Merge != nil {
		return s.awaitMerge(mv.At)
	}
	closeSortie(s, StatusSucceeded, mv.At)
	s.Current = ""
	return StatusSucceeded
}

func Merged(m Mission, s State, step string) bool {
	if s.Steps[step].Status != StepPassed {
		return false
	}
	cp := checkpointAfter(m, step)
	return cp == "" || s.Checkpoints[cp].Status == CheckpointAccepted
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
			ss.Status, ss.Base = StepPending, ""
			if cp := checkpointAfter(m, st.ID); cp != "" {
				s.Checkpoints[cp] = CheckState{Status: CheckpointNotReached}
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
	s.Sorties = append(s.Sorties, Sortie{Number: s.Sortie, Request: mv.Request, Captain: mv.Captain, Started: mv.At, How: how, Branch: branch})
}

func closeSortie(s *State, outcome MissionStatus, at string) {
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
	switch s.Status {
	case legacyReview:
		s.Status = StatusWaiting
	case legacyDone:
		s.Status = StatusSucceeded
	case legacyClosed:
		s.Status = StatusSucceeded
		for _, st := range m.Steps {
			if s.Steps[st.ID].Status != StepPassed {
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
