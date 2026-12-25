package holotable

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

// DemoTasks is the prototype's task source: the demo missions' steps held in
// memory, with board's task fields and task.* events. It is safe for
// concurrent use; Advance applies the next scripted event, so live updates
// show without a ledger.
type DemoTasks struct {
	mu      sync.Mutex
	tasks   []*Task
	events  map[string][]TaskEvent
	version int64
	changed chan struct{} // closed and replaced on every change
	script  []demoMove
}

// demoMove is one scripted live change: an event for a task, timed when it
// is applied.
type demoMove struct {
	id    string
	event TaskEvent
	lease time.Duration // for claimed: the lease from now
}

// demoTask is a seeded step and its history; at is relative to the seed time.
type demoTask struct {
	mission, step, title string
	labels               map[string]string
	by                   string
	history              []demoEvent
}

type demoEvent struct {
	at    time.Duration // before the seed time
	typ   string
	by    string
	needs []string
	for_  string
	kind  string
	note  string
	until time.Duration // a lease's end, relative to the seed time (may be past)
}

const (
	demoRepo = "dotfiles"
	capLB    = "aviral/captain-ledger-to-bus"
	trpLB    = "aviral/trooper-ledger-to-bus-1"
)

func area(a string, more ...string) map[string]string {
	l := map[string]string{"area": a}
	for i := 0; i+1 < len(more); i += 2 {
		l[more[i]] = more[i+1]
	}
	return l
}

const (
	hr  = time.Hour
	mi  = time.Minute
	sec = time.Second
)

// demoSteps are the demo missions' steps, covering every board state:
// completed, blocked for a review checkpoint, waiting, claimed with a live
// lease, claimed with a lapsed lease (ready, "lease ran out"), blocked for
// input, ready for one actor, failed and canceled.
var demoSteps = []demoTask{
	{mission: "bus-store", step: "S01", title: "Store port: Post, Read, Channels and Inbox", labels: area("store"), by: capBS, history: []demoEvent{
		{at: 50 * hr, typ: "created", by: capBS},
		{at: 49 * hr, typ: "claimed", by: trpBS, until: -48*hr - 45*mi},
		{at: 30 * hr, typ: "completed", by: trpBS, note: "Port frozen: threads one level deep, ReplyTo is quote-only"},
	}},
	{mission: "bus-store", step: "S02", title: "SQLite adapter on modernc, WAL and a busy timeout", labels: area("store"), by: capBS, history: []demoEvent{
		{at: 50*hr - 1*mi, typ: "created", by: capBS, needs: []string{"bus-store/S01"}},
		{at: 30 * hr, typ: "ready"},
		{at: 29 * hr, typ: "claimed", by: trpBS, until: -28*hr - 45*mi},
		{at: 28*hr + 50*mi, typ: "renewed", by: trpBS, until: -28*hr - 35*mi},
		{at: 6 * hr, typ: "blocked", by: capBS, kind: "review", note: "Judge approved: ConcurrentWriters passes against two handles. Accept or revise the checkpoint."},
	}},
	{mission: "bus-store", step: "S03", title: "CLI verbs: whoami, actors, channels, post, reply, read", labels: area("cli"), by: capBS, history: []demoEvent{
		{at: 50*hr - 2*mi, typ: "created", by: capBS, needs: []string{"bus-store/S01"}},
		{at: 30 * hr, typ: "ready"},
		{at: 5*hr + 50*mi, typ: "claimed", by: trpBS, until: -5*hr - 35*mi},
		{at: 5*hr + 40*mi, typ: "renewed", by: trpBS, until: -5*hr - 25*mi},
		{at: 6 * mi, typ: "renewed", by: trpBS, until: 9*mi + 32*sec},
	}},
	{mission: "bus-store", step: "S04", title: "tail, wait and inbox --wait", labels: area("cli"), by: capBS, history: []demoEvent{
		{at: 50*hr - 3*mi, typ: "created", by: capBS, needs: []string{"bus-store/S02", "bus-store/S03"}},
	}},
	{mission: "holotable-comms", step: "S01", title: "Shell, layout, keymap and a demo store", labels: area("ui"), by: capHC, history: []demoEvent{
		{at: 26 * hr, typ: "created", by: capHC, needs: []string{"bus-store/S01"}},
		{at: 6 * hr, typ: "ready"},
		{at: 5*hr + 55*mi, typ: "claimed", by: trpHT, until: -5*hr - 40*mi},
		{at: 3 * hr, typ: "completed", by: trpHT, note: "The frame fits 80x24; the s01 tape is rendered"},
	}},
	{mission: "holotable-comms", step: "S02", title: "Read channels and threads with live updates", labels: area("ui"), by: capHC, history: []demoEvent{
		{at: 26*hr - 1*mi, typ: "created", by: capHC, needs: []string{"holotable-comms/S01"}},
		{at: 3 * hr, typ: "ready"},
		{at: 2*hr + 10*mi, typ: "claimed", by: trpHT, until: -1*hr - 55*mi},
		{at: 2 * mi, typ: "renewed", by: trpHT, until: 13*mi + 10*sec},
	}},
	{mission: "holotable-comms", step: "S03", title: "Composer: post and reply from the TUI", labels: area("ui"), by: capHC, history: []demoEvent{
		{at: 26*hr - 2*mi, typ: "created", by: capHC, needs: []string{"holotable-comms/S01"}},
		{at: 3 * hr, typ: "ready"},
		{at: 2*hr + 30*mi, typ: "claimed", by: trpHT2, until: -2*hr - 15*mi},
		{at: 16 * mi, typ: "renewed", by: trpHT2, until: -47 * sec},
	}},
	{mission: "holotable-comms", step: "S04", title: "Inbox, threads, and follows", labels: area("ui"), by: capHC, history: []demoEvent{
		{at: 26*hr - 3*mi, typ: "created", by: capHC, needs: []string{"holotable-comms/S02", "holotable-comms/S03"}},
	}},
	{mission: "holotable-comms", step: "S05", title: "Jump and filters", labels: area("ui", "priority", "low"), by: capHC, history: []demoEvent{
		{at: 26*hr - 4*mi, typ: "created", by: capHC, needs: []string{"holotable-comms/S01"}},
		{at: 3 * hr, typ: "ready"},
		{at: 58 * mi, typ: "blocked", by: capHC, kind: "needs_input", note: "ctrl+k or ctrl+p for the jump? Some terminals take ctrl+k."},
	}},
	{mission: "ledger-to-bus", step: "S01", title: "Mirror mission events onto the bus", labels: area("ledger", "priority", "high"), by: capLB, history: []demoEvent{
		{at: 20 * hr, typ: "created", by: capLB, needs: []string{"bus-store/S01"}, for_: capLB},
		{at: 6 * hr, typ: "ready"},
	}},
	{mission: "ledger-to-bus", step: "S02", title: "Import asks/*.json once", labels: area("ledger"), by: capLB, history: []demoEvent{
		{at: 20*hr - 1*mi, typ: "created", by: capLB},
		{at: 5 * hr, typ: "claimed", by: trpLB, until: -4*hr - 45*mi},
		{at: 4*hr + 50*mi, typ: "renewed", by: trpLB, until: -4*hr - 35*mi},
		{at: 4*hr + 40*mi, typ: "failed", by: trpLB, note: "A rerun double-posts: the asks have no idempotency key to dedupe on"},
	}},
	{mission: "ledger-to-bus", step: "S03", title: "Poll asks from the commander drain", labels: area("ledger"), by: capLB, history: []demoEvent{
		{at: 20*hr - 2*mi, typ: "created", by: capLB},
		{at: 4 * hr, typ: "canceled", by: human, note: "Superseded by inbox --wait in bus-store S04"},
	}},
}

// demoMoves are the live changes Advance applies, in order.
var demoMoves = []demoMove{
	{id: "dotfiles/ledger-to-bus/S01", event: TaskEvent{Type: "claimed", By: capLB}, lease: 15 * mi},
	{id: "dotfiles/bus-store/S03", event: TaskEvent{Type: "completed", By: trpBS, Note: "Judge approved; --mark now advances each channel's read position"}},
	{id: "dotfiles/holotable-comms/S03", event: TaskEvent{Type: "claimed", By: trpHT2}, lease: 10 * mi},
	{id: "dotfiles/bus-store/S02", event: TaskEvent{Type: "unblocked", By: human}},
	{id: "dotfiles/bus-store/S02", event: TaskEvent{Type: "claimed", By: trpBS}, lease: 15 * mi},
	{id: "dotfiles/holotable-comms/S02", event: TaskEvent{Type: "completed", By: trpHT, Note: "Channel and thread panes follow Wait live; selection stays put"}},
}

// NewDemoTasks builds the demo task source as of at, linking each step to its
// thread root in threads (by full step id) where it has one.
func NewDemoTasks(at time.Time, threads map[string]int64) *DemoTasks {
	d := &DemoTasks{events: map[string][]TaskEvent{}, version: 1, changed: make(chan struct{}), script: slices.Clone(demoMoves)}
	for i, st := range demoSteps {
		id := demoRepo + "/" + st.mission + "/" + st.step
		t := &Task{ID: id, Step: st.step, Title: st.title, Channel: "m/" + demoRepo + "/" + st.mission,
			Labels: st.labels, Owner: human, By: st.by, Thread: threads[id]}
		for _, e := range st.history {
			ev := TaskEvent{Type: e.typ, By: e.by, At: at.Add(-e.at), For: e.for_, Kind: e.kind, Note: e.note}
			for _, n := range e.needs {
				ev.Needs = append(ev.Needs, demoRepo+"/"+n)
			}
			if e.typ == "claimed" || e.typ == "renewed" {
				ev.Until = at.Add(e.until)
			}
			if e.typ == "created" {
				// Seconds apart, so the oldest-first order is the script's.
				ev.At = ev.At.Add(time.Duration(i) * time.Second)
				t.CreatedAt = ev.At
			}
			d.fold(t, ev)
			d.events[id] = append(d.events[id], ev)
		}
		d.tasks = append(d.tasks, t)
	}
	return d
}

// SeedDemoTasks builds the demo task source over a store seeded by SeedDemo,
// as of now.
func SeedDemoTasks(ctx context.Context, s bus.Store) (*DemoTasks, error) {
	threads, err := demoThreads(ctx, s)
	if err != nil {
		return nil, err
	}
	return NewDemoTasks(time.Now(), threads), nil
}

// demoThreads links each demo step to the root in its mission channel
// labelled step=SNN that has the most replies.
func demoThreads(ctx context.Context, s bus.Store) (map[string]int64, error) {
	threads := map[string]int64{}
	for _, st := range demoSteps {
		ch := "m/" + demoRepo + "/" + st.mission
		msgs, err := s.Read(ctx, bus.ReadFilter{Channel: ch})
		if err != nil {
			return nil, fmt.Errorf("seed tasks: %w", err)
		}
		replies := map[int64]int{}
		for _, msg := range msgs {
			if msg.Re != 0 {
				replies[msg.Re]++
			}
		}
		best := int64(0)
		for _, msg := range msgs {
			if msg.Re == 0 && msg.Labels["step"] == st.step && (best == 0 || replies[msg.ID] > replies[best]) {
				best = msg.ID
			}
		}
		if best != 0 {
			threads[demoRepo+"/"+st.mission+"/"+st.step] = best
		}
	}
	return threads, nil
}

// fold applies one event to t, as board's foldTask does; an event from a
// state it does not apply to changes nothing.
func (d *DemoTasks) fold(t *Task, e TaskEvent) {
	switch e.Type {
	case "created":
		t.Needs, t.For = e.Needs, e.For
		t.State = TaskReady
		if len(t.Needs) > 0 {
			t.State = TaskWaiting
		}
	case "assigned":
		t.For = e.For
	case "ready":
		if t.State == TaskWaiting {
			t.State = TaskReady
		}
	case "claimed":
		// Only from ready, as board's fold: a lapsed claim is expired first
		// (Apply records that), so the history says the lease ran out.
		if t.State == TaskReady {
			t.State, t.Epoch, t.Claim = TaskClaimed, t.Epoch+1, &TaskClaim{Actor: e.By, Until: e.Until}
		}
	case "renewed":
		if t.State == TaskClaimed {
			t.Claim.Until = e.Until
		}
	case "released", "expired":
		if t.State == TaskClaimed {
			t.State, t.Claim = TaskReady, nil
		}
	case "completed":
		if t.State == TaskClaimed {
			t.State, t.Claim, t.Result = TaskCompleted, nil, e.Note
		}
	case "failed":
		if t.State == TaskClaimed {
			t.State, t.Claim, t.Reason = TaskFailed, nil, e.Note
		}
	case "blocked":
		if t.State == TaskWaiting || t.State == TaskReady || t.State == TaskClaimed {
			t.State, t.Claim, t.Blocked = TaskBlocked, nil, &TaskHold{Kind: e.Kind, Reason: e.Note}
		}
	case "unblocked":
		if t.State == TaskBlocked {
			t.State, t.Blocked = TaskReady, nil
			if d.unmet(t) {
				t.State = TaskWaiting
			}
		}
	case "canceled":
		if t.State != TaskCompleted && t.State != TaskCanceled {
			t.State, t.Claim, t.Reason = TaskCanceled, nil, e.Note
		}
	case "reopened":
		if t.State == TaskFailed {
			t.State, t.Reason = TaskReady, ""
		}
	}
}

// unmet reports whether a task it needs has not completed.
func (d *DemoTasks) unmet(t *Task) bool {
	for _, n := range t.Needs {
		if need := d.find(n); need == nil || need.State != TaskCompleted {
			return true
		}
	}
	return false
}

func (d *DemoTasks) find(id string) *Task {
	for _, t := range d.tasks {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func cloneTask(t *Task) Task {
	c := *t
	c.Needs = slices.Clone(t.Needs)
	if t.Claim != nil {
		cl := *t.Claim
		c.Claim = &cl
	}
	if t.Blocked != nil {
		b := *t.Blocked
		c.Blocked = &b
	}
	if c.State == TaskBlocked && c.Blocked.Kind == "review" {
		c.Checkpoint = "C01"
	}
	c.Allows = demoAllows(c)
	return c
}

func demoAllows(t Task) []mission.Action {
	switch t.State {
	case TaskReady, TaskClaimed:
		return []mission.Action{"claim", "cancel"}
	case TaskBlocked:
		return []mission.Action{"accept", "retry", "cancel"}
	case TaskFailed:
		return []mission.Action{"reopen"}
	case TaskWaiting:
		return []mission.Action{"cancel"}
	}
	return nil
}

// List returns the tasks matching f, oldest first. A named state is matched
// as it is now.
func (d *DemoTasks) List(ctx context.Context, f TaskFilter) ([]Task, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	var out []Task
	for _, t := range d.tasks {
		if taskMatches(*t, f, now) {
			out = append(out, cloneTask(t))
		}
	}
	slices.SortStableFunc(out, byWritten)
	return out, nil
}

// Get returns one task and its events, oldest first.
func (d *DemoTasks) Get(ctx context.Context, id string) (Task, []TaskEvent, error) {
	if err := ctx.Err(); err != nil {
		return Task{}, nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.find(id)
	if t == nil {
		return Task{}, nil, fmt.Errorf("no task %s", id)
	}
	return cloneTask(t), slices.Clone(d.events[id]), nil
}

// Wait blocks until the version is past after.
func (d *DemoTasks) Wait(ctx context.Context, after int64) (int64, error) {
	for {
		d.mu.Lock()
		v, ch := d.version, d.changed
		d.mu.Unlock()
		if v > after {
			return v, nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// Apply records event e for task id at e.At (now when zero), folds it, makes
// ready any task waiting only on a task that just completed, and wakes Wait.
func (d *DemoTasks) Apply(id string, e TaskEvent) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.find(id)
	if t == nil {
		return fmt.Errorf("no task %s", id)
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	// A claim on a lapsed lease: the lease ran out first, at its end.
	if e.Type == "claimed" && t.State == TaskClaimed && t.Claim != nil && !t.Claim.Until.After(e.At) {
		expired := TaskEvent{Type: "expired", At: t.Claim.Until}
		d.fold(t, expired)
		d.events[id] = append(d.events[id], expired)
	}
	d.fold(t, e)
	d.events[id] = append(d.events[id], e)
	if t.State == TaskCompleted {
		for _, w := range d.tasks {
			if w.State == TaskWaiting && slices.Contains(w.Needs, id) && !d.unmet(w) {
				ready := TaskEvent{Type: "ready", At: e.At}
				d.fold(w, ready)
				d.events[w.ID] = append(d.events[w.ID], ready)
			}
		}
	}
	d.version++
	close(d.changed)
	d.changed = make(chan struct{})
	return nil
}

// Advance applies the next scripted change at now and reports whether one
// was left.
func (d *DemoTasks) Advance(now time.Time) bool {
	d.mu.Lock()
	if len(d.script) == 0 {
		d.mu.Unlock()
		return false
	}
	mv := d.script[0]
	d.script = d.script[1:]
	d.mu.Unlock()
	e := mv.event
	e.At = now
	if mv.lease > 0 {
		e.Until = now.Add(mv.lease)
	}
	return d.Apply(mv.id, e) == nil
}

// Run advances the script every interval until it ends or ctx does.
func (d *DemoTasks) Run(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if !d.Advance(now) {
				return
			}
		}
	}
}

// shortStep is how a task id shows beside a task of mission: the step alone
// in the same mission, else mission/step.
func shortStep(id, mission string) string {
	parts := strings.Split(id, "/")
	if len(parts) < 3 {
		return id
	}
	if parts[len(parts)-2] == mission {
		return parts[len(parts)-1]
	}
	return parts[len(parts)-2] + "/" + parts[len(parts)-1]
}

// missionOf is a task id's mission slug.
func missionOf(id string) string {
	parts := strings.Split(id, "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[len(parts)-2]
}
