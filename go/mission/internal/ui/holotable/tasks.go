package holotable

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// TaskState is a step's state on board's task model.
type TaskState string

// The seven board states, in board's tab order.
const (
	TaskWaiting   TaskState = "waiting"
	TaskReady     TaskState = "ready"
	TaskClaimed   TaskState = "claimed"
	TaskBlocked   TaskState = "blocked"
	TaskCompleted TaskState = "completed"
	TaskFailed    TaskState = "failed"
	TaskCanceled  TaskState = "canceled"
)

// openStates are the states the open tab lists, by stored state.
var openStates = []TaskState{TaskWaiting, TaskReady, TaskClaimed, TaskBlocked}

// taskTabs are board's state tabs, in order. open is the default.
var taskTabs = []string{"open", "waiting", "ready", "claimed", "blocked", "completed", "failed", "canceled", "all"}

// TaskClaim is who holds a claimed task and until when.
type TaskClaim struct {
	Actor string
	Until time.Time
}

// TaskHold is why a blocked task is held for a person.
type TaskHold struct {
	Kind   string // e.g. review, needs_input; may be empty
	Reason string
}

// Task is one mission step with board's task fields. ID is the step's full
// id, REPO/SLUG/SNN; Step is the short id the rows show.
type Task struct {
	ID        string
	Step      string
	Title     string
	Channel   string
	Labels    map[string]string
	State     TaskState // the stored state; stateNow gives the state now
	Owner     string    // the principal that made it a task
	By        string    // the actor it did that as
	For       string    // the one actor that may claim it; empty for the pool
	Needs     []string  // ids of the tasks it waits for
	Epoch     int
	Claim     *TaskClaim
	Blocked   *TaskHold
	Result    string
	Reason    string
	CreatedAt time.Time
	// Thread is the step's thread root on the bus, 0 when it has none.
	Thread int64
}

// TaskEvent is one task.* event, as board's live feed carries them.
type TaskEvent struct {
	Type  string // created, assigned, needs_changed, ready, claimed, renewed, released, expired, completed, failed, blocked, unblocked, canceled, reopened
	By    string
	At    time.Time
	Needs []string
	For   string
	Kind  string
	Note  string // the result, or the reason
	Until time.Time
}

// TaskFilter is board's task list filter. State is open, all, or a state by
// name; Channel is a channel, or a prefix ending in "/"; Labels are key,
// key=value or key=a|b, all of which must match.
type TaskFilter struct {
	State   string
	Channel string
	Labels  []string
	Owner   string
	For     string
}

// TaskSource is what the tasks view reads. The demo source implements it
// now; holotable-tasks swaps in one over the mission ledger.
type TaskSource interface {
	// List returns the tasks matching f, oldest first.
	List(ctx context.Context, f TaskFilter) ([]Task, error)
	// Get returns one task and its events, oldest first.
	Get(ctx context.Context, id string) (Task, []TaskEvent, error)
	// Wait blocks until the source's version is past after, then returns the
	// new version; it returns ctx.Err() when ctx ends first.
	Wait(ctx context.Context, after int64) (int64, error)
}

// stateNow is board's effective state: a claim whose lease has run out reads
// as ready, though the stored state is still claimed.
func stateNow(t Task, now time.Time) TaskState {
	if t.State == TaskClaimed && t.Claim != nil && !t.Claim.Until.After(now) {
		return TaskReady
	}
	return t.State
}

// lapsed reports a claim whose lease has run out.
func lapsed(t Task, now time.Time) bool {
	return t.State == TaskClaimed && stateNow(t, now) == TaskReady
}

// inChannel is board's channel match: a path, or with a trailing "/" the path
// and everything under it. A bare mission slug matches its channel too, since
// the rows show channels by that name.
func inChannel(channel, wanted string) bool {
	if strings.HasSuffix(wanted, "/") {
		return channel == strings.TrimSuffix(wanted, "/") || strings.HasPrefix(channel, wanted)
	}
	return channel == wanted || channelName(channel) == wanted
}

// hasLabel matches key, key=value, or key=a|b.
func hasLabel(labels map[string]string, want string) bool {
	k, v, ok := strings.Cut(want, "=")
	got, has := labels[k]
	if !has {
		return false
	}
	return !ok || slices.Contains(strings.Split(v, "|"), got)
}

// taskMatches is board's taskMatches: open is what the task wears, a state by
// name is what it is now, so a lapsed claim lists as ready.
func taskMatches(t Task, f TaskFilter, now time.Time) bool {
	if f.Channel != "" && !inChannel(t.Channel, f.Channel) {
		return false
	}
	switch f.State {
	case "", "open":
		if !slices.Contains(openStates, t.State) {
			return false
		}
	case "all":
	default:
		if string(stateNow(t, now)) != f.State {
			return false
		}
	}
	if f.Owner != "" && t.Owner != f.Owner && shortName(t.Owner) != f.Owner {
		return false
	}
	if f.For != "" && t.For != f.For && shortName(t.For) != f.For {
		return false
	}
	for _, l := range f.Labels {
		if !hasLabel(t.Labels, l) {
			return false
		}
	}
	return true
}

// byWritten sorts oldest first, by creation time and then id, with the
// step's number compared as a number, so S9 sorts before S10.
func byWritten(a, b Task) int {
	if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
		return c
	}
	return compareIDs(a.ID, b.ID)
}

// compareIDs orders task ids by their mission path, then by step number
// (S9 before S10), then as text.
func compareIDs(a, b string) int {
	ap, as, _ := cutLast(a, "/")
	bp, bs, _ := cutLast(b, "/")
	if c := strings.Compare(ap, bp); c != 0 {
		return c
	}
	an, aok := stepNumber(as)
	bn, bok := stepNumber(bs)
	if aok && bok && an != bn {
		return cmp.Compare(an, bn)
	}
	return strings.Compare(a, b)
}

func cutLast(s, sep string) (string, string, bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return "", s, false
}

// stepNumber is a step id's number: S09 is 9.
func stepNumber(step string) (int, bool) {
	digits := strings.TrimLeftFunc(step, func(r rune) bool { return r < '0' || r > '9' })
	if digits == "" || len(digits) == len(step) {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	return n, err == nil
}

// nameOf is board's shown name: user/profile is "profile via user".
func nameOf(actor string) string {
	if user, profile, ok := strings.Cut(actor, "/"); ok {
		return profile + " via " + user
	}
	return actor
}

// ago is board's age: now under 5s, then 12s, 4m, 3h, 2d.
func ago(t, now time.Time) string {
	d := max(0, now.Sub(t))
	s := int(d.Round(time.Second) / time.Second)
	switch {
	case d < 5*time.Second:
		return "now"
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm", s/60)
	case s < 86400:
		return fmt.Sprintf("%dh", s/3600)
	}
	return fmt.Sprintf("%dd", s/86400)
}

// leaseClock is board's clock: 58:12, or 1h 02m past an hour, rounding up.
func leaseClock(d time.Duration) string {
	s := int((max(0, d) + time.Second - 1) / time.Second)
	h, mnt := s/3600, (s%3600)/60
	if h > 0 {
		return fmt.Sprintf("%dh %02dm", h, mnt)
	}
	return fmt.Sprintf("%d:%02d", mnt, s%60)
}

// lease is board's Lease: "9:12 left", or "lease ran out".
func lease(c *TaskClaim, now time.Time) string {
	if c == nil || !c.Until.After(now) {
		return "lease ran out"
	}
	return leaseClock(c.Until.Sub(now)) + " left"
}

// noteLine is a note's first line, at most 60 characters, as vb tail cuts it.
func noteLine(s string) string {
	s = firstLine(s)
	if r := []rune(s); len(r) > 60 {
		return string(r[:59]) + "…"
	}
	return s
}

// eventLine is board's vb tail wording of a task event, after "task ".
// name gives an actor's shown name: board's nameOf, or the holotable rule
// that drops "via user" for the acting user's actors.
func eventLine(e TaskEvent, short, name func(string) string) string {
	by := ""
	if e.By != "" {
		by = " by " + name(e.By)
	}
	more := func(parts ...string) string {
		var out string
		for _, p := range parts {
			if p != "" {
				out += " · " + p
			}
		}
		return out
	}
	needs := func() string {
		var ids []string
		for _, id := range e.Needs {
			ids = append(ids, short(id))
		}
		return strings.Join(ids, " ")
	}
	forWhom := ""
	if e.For != "" {
		forWhom = "for " + shortName(e.For)
	}
	switch e.Type {
	case "created":
		n := ""
		if len(e.Needs) > 0 {
			n = "needs " + needs()
		}
		return "created" + by + more(n, forWhom)
	case "assigned":
		if e.For != "" {
			return "assigned to " + shortName(e.For) + by
		}
		return "unassigned" + by
	case "needs_changed":
		if len(e.Needs) == 0 {
			return "needs nothing" + by
		}
		return "needs " + needs() + by
	case "ready":
		return "ready"
	case "expired":
		return "lease ran out"
	case "completed":
		return "completed" + by + more(noteLine(e.Note))
	case "failed":
		return "failed" + by + more(noteLine(e.Note))
	case "blocked":
		return "blocked" + by + more(e.Kind, noteLine(e.Note))
	case "canceled":
		return "canceled" + by + more(noteLine(e.Note))
	}
	return e.Type + by
}

// taskMoves is board's moves(): what the viewer may do with a task. The
// prototype holds no claims, so held never holds.
type taskMoves struct {
	claim, held, hold, unblock, reopen, assign, pool, cancel bool
	// elsewhere is board's: the viewer holds the claim, but not from here,
	// so it stays held until the lease ends.
	elsewhere bool
}

func movesFor(t Task, viewer string, now time.Time) taskMoves {
	cur := stateNow(t, now)
	finished := cur == TaskCompleted || cur == TaskFailed || cur == TaskCanceled
	// The owner changes it: the principal itself, or the actor it made the
	// task as.
	owns := viewer == t.Owner || viewer == t.By
	return taskMoves{
		elsewhere: cur == TaskClaimed && t.Claim != nil && t.Claim.Actor == viewer,
		claim:     cur == TaskReady && (t.For == "" || t.For == viewer),
		hold:      owns && (cur == TaskWaiting || cur == TaskReady),
		unblock:   owns && cur == TaskBlocked,
		reopen:    owns && cur == TaskFailed,
		assign:    owns && !finished,
		pool:      owns && !finished && t.For != "",
		cancel:    owns && cur != TaskCompleted && cur != TaskCanceled,
	}
}
