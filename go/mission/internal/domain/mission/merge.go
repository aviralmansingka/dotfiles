package mission

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	FixTitle = "Fix: "
	fixLimit = 3
)

type Trouble string

const (
	TroubleNone     Trouble = ""
	TroubleConflict Trouble = "conflict"
	TroubleChecks   Trouble = "checks"
	TroubleChanges  Trouble = "changes"
	TroubleDequeued Trouble = "dequeued"
	TroubleClosed   Trouble = "closed"
)

type Merge struct {
	Since    string    `yaml:"since,omitempty" json:"since,omitempty"`
	Head     string    `yaml:"head,omitempty" json:"head,omitempty"`
	Detail   string    `yaml:"detail,omitempty" json:"detail,omitempty"`
	Troubles []Trouble `yaml:"troubles,omitempty" json:"troubles,omitempty"`
	Told     []Trouble `yaml:"told,omitempty" json:"told,omitempty"`
	Stuck    Trouble   `yaml:"stuck,omitempty" json:"stuck,omitempty"`
	Queued   bool      `yaml:"queued,omitempty" json:"queued,omitempty"`
	Fixes    []Fix     `yaml:"fixes,omitempty" json:"fixes,omitempty"`
}

type Fix struct {
	Step     string    `yaml:"step" json:"step"`
	Title    string    `yaml:"title" json:"title"`
	Troubles []Trouble `yaml:"troubles,omitempty" json:"troubles,omitempty"`
}

func (s State) Waits() (since, note string) {
	switch {
	case s.Status == StatusParked && s.Parked != nil:
		return s.Parked.At, s.Parked.Note
	case s.Merging() && s.Merge != nil:
		return s.Merge.Since, ""
	}
	return "", ""
}

type Checkup struct {
	At    string `yaml:"at,omitempty" json:"at,omitempty"`
	Found string `yaml:"found,omitempty" json:"found,omitempty"`
	Next  string `yaml:"next,omitempty" json:"next,omitempty"`
}

type PullLook struct {
	Head     string
	Queued   bool
	Detail   string
	Troubles []Trouble
	Reasons  []string
	Gone     []Trouble
}

func (s State) underway(m Mission) MissionStatus {
	if s.Merge != nil {
		if _, e := nextUnmerged(m, s); e != nil {
			return StatusMerging
		}
	}
	return StatusRunning
}

func (r Record) AwaitsMerge() bool {
	switch r.State.Status {
	case StatusMerging, StatusWaiting, StatusParked:
		return r.State.underway(r.Mission) == StatusMerging
	}
	return false
}

func (s State) Merging() bool {
	return s.Status == StatusMerging || s.Status == StatusWaiting && s.Merge != nil && s.Question != "" && s.Pending == ""
}

func (s State) AwaitsOutside() bool { return s.Status.AwaitsOutside() || s.Merging() }

func (s *State) awaitMerge(at string) MissionStatus {
	fresh := Merge{Since: at}
	if s.Merge != nil {
		fresh = *s.Merge
		fresh.Detail, fresh.Troubles = "", nil
	}
	s.Merge, s.Current = &fresh, ""
	if s.Question != "" {
		return StatusWaiting
	}
	return StatusMerging
}

func (s *State) recordFix(st Step) {
	if !s.Merging() || s.Merge == nil || !strings.HasPrefix(st.Title, FixTitle) {
		return
	}
	next := *s.Merge
	next.Fixes = append(slices.Clone(next.Fixes), Fix{Step: st.ID, Title: st.Title, Troubles: next.Troubles})
	s.Merge = &next
}

func (g Merge) exhausted(t Trouble) bool {
	return len(g.Fixes) >= fixLimit && !slices.ContainsFunc(g.Fixes[len(g.Fixes)-fixLimit:], func(f Fix) bool {
		return !slices.Contains(f.Troubles, t)
	})
}

func (g Merge) tried(t Trouble) string {
	var out []string
	for _, f := range slices.Backward(g.Fixes) {
		if !slices.Contains(f.Troubles, t) {
			break
		}
		out = append(out, f.Step+" "+strings.TrimPrefix(f.Title, FixTitle))
	}
	slices.Reverse(out)
	return strings.Join(out, "; ")
}

func (g *Merge) solved(gone []Trouble) {
	isGone := func(t Trouble) bool { return slices.Contains(gone, t) }
	g.Told = slices.DeleteFunc(slices.Clone(g.Told), isGone)
	g.Fixes = slices.Clone(g.Fixes)
	for i, f := range g.Fixes {
		g.Fixes[i].Troubles = slices.DeleteFunc(slices.Clone(f.Troubles), isGone)
	}
	if isGone(g.Stuck) {
		g.Stuck = TroubleNone
	}
}

func (g Merge) leftQueue(look PullLook) bool {
	return !look.Queued && !slices.Contains(look.Troubles, TroubleClosed) &&
		(g.Queued || g.Head == look.Head && slices.Contains(g.Troubles, TroubleDequeued))
}

func (r *Record) LookedAt(look PullLook) bool {
	r.State.MergeNote, r.State.MergeStuck = "", ""
	if !r.State.Merging() || r.State.Merge == nil {
		return false
	}
	old := *r.State.Merge
	next := old
	gone := look.Gone
	if look.Queued {
		gone = append(slices.Clone(gone), TroubleDequeued)
	}
	next.solved(gone)
	if old.Head != look.Head {
		next.Told = nil
	}
	if old.leftQueue(look) {
		look.Troubles = append(slices.Clone(look.Troubles), TroubleDequeued)
		look.Reasons = append(slices.Clone(look.Reasons), "It left the merge queue without merging.")
		if len(look.Troubles) == 1 {
			look.Detail = "left the merge queue"
		}
	}
	var news []string
	for i, t := range look.Troubles {
		if slices.Contains(next.Told, t) {
			continue
		}
		next.Told = append(next.Told, t)
		switch {
		case !next.exhausted(t):
			news = append(news, look.Reasons[i])
		case next.Stuck != t:
			next.Stuck = t
			r.State.MergeStuck = look.Reasons[i] + " Three fixes in a row did not solve it: " + next.tried(t) + "."
		}
	}
	next.Head, next.Queued, next.Troubles = look.Head, look.Queued, look.Troubles
	next.Detail = cmp.Or(look.Detail, next.Detail)
	r.State.Merge, r.State.MergeNote = &next, strings.Join(news, "\n")
	return !reflect.DeepEqual(old, next)
}

func (r *Record) MergeDone(note string) error {
	st, e := Transition(*r, Move{Event: "merge", At: Now()}, "general")
	if e != nil {
		return e
	}
	r.State = st
	r.State.ClosedAt, r.State.CloseNote = Now(), note
	return nil
}

func (r Record) FixStep(text string) Step {
	last := r.Mission.Steps[len(r.Mission.Steps)-1]
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if short := []rune(line); len(short) > 72 {
		line = strings.TrimSpace(string(short[:71])) + "…"
	}
	n := 0
	for _, st := range r.Mission.Steps {
		if v, e := strconv.Atoi(strings.TrimPrefix(st.ID, "S")); e == nil {
			n = max(n, v)
		}
	}
	return Step{
		ID: fmt.Sprintf("S%02d", n+1), Title: FixTitle + line,
		Instructions: strings.TrimSpace(text) + "\n\n" + r.landingRules(),
		Acceptance:   "The pull request can be merged and still meets the goal.",
		Checks:       last.Checks, Labels: last.Labels,
	}
}

func (r Record) landingRules() string {
	base, branch := "main", MissionBranch(r.Mission.Slug)
	if b := r.State.Runtime; b != nil {
		base, branch = b.PullRequestBase(), b.Branch
	}
	return "Run `git fetch origin` first. Bring in `origin/" + base + "` with `git merge`, and `origin/" + branch +
		"` too if it holds commits this branch lacks. Never rebase, never force-push, and never skip or weaken a test. The CLI pushes the branch when the step completes."
}

func (r Record) MergeWait() string {
	g := r.State.Merge
	if g == nil {
		return ""
	}
	if r.State.Status == StatusRunning {
		if n := len(g.Fixes); n > 0 {
			return g.Fixes[n-1].doing()
		}
		return ""
	}
	if pr := r.State.PullRequest; pr != nil && pr.Error != "" {
		if pr.URL == "" {
			return "the pull request did not open"
		}
		return "the branch could not be pushed"
	}
	if g.Detail != "" {
		return g.Detail
	}
	if r.State.PullRequestURL() == "" {
		return "the pull request is not open yet"
	}
	return "waiting for GitHub"
}

func (f Fix) doing() string {
	switch {
	case slices.Contains(f.Troubles, TroubleConflict):
		return "fixing a conflict"
	case slices.Contains(f.Troubles, TroubleChecks):
		return "fixing a failed check"
	case slices.Contains(f.Troubles, TroubleChanges):
		return "making the requested changes"
	}
	return "fixing the pull request"
}

func (r *Record) AskRun(step, run string) (*Attempt, error) {
	if !r.AwaitsMerge() && r.State.Question == "" {
		return r.State.HeldRun(run)
	}
	if run != "" {
		return FindAttempt(&r.State, run)
	}
	for i := len(r.State.Attempts) - 1; i >= 0; i-- {
		if a := &r.State.Attempts[i]; step == "" || a.Step == step {
			return a, nil
		}
	}
	return nil, Problem("not_found", "%s has no run to ask about", cmp.Or(step, r.Handle))
}

func (s State) LastCheck() string {
	if s.Checkup == nil {
		return ""
	}
	return s.Checkup.At
}

func (s *State) PlanCheck(to Checkup) bool {
	if !s.AwaitsOutside() {
		return false
	}
	var next Checkup
	if s.Checkup != nil {
		next = *s.Checkup
	}
	next.At, next.Next = cmp.Or(to.At, next.At), to.Next
	if next == (Checkup{}) && s.Checkup == nil || s.Checkup != nil && next == *s.Checkup {
		return false
	}
	s.Checkup = &next
	return true
}

func (s *State) CheckFound(note string) bool {
	if s.Checkup == nil || s.Checkup.Found == note {
		return false
	}
	next := *s.Checkup
	next.Found = note
	s.Checkup = &next
	return true
}

func (s State) NextCheck() time.Time {
	if s.Checkup == nil || !s.AwaitsOutside() {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, s.Checkup.Next)
	return t
}
