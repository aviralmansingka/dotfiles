package holotable

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

type DemoBoard struct {
	mu      sync.Mutex
	steps   []*BoardStep
	events  map[string][]BoardEvent
	version int64
	changed chan struct{} // closed and replaced on every change
	script  []demoMove
}

// demoMove is one scripted live change: an event for a task, timed when it
// is applied.
type demoMove struct {
	id    string
	event BoardEvent
	lease time.Duration // for claimed: the lease from now
}

// demoStep is a seeded step and its history; at is relative to the seed time.
type demoStep struct {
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

var demoSteps = []demoStep{
	{mission: "bus-store", step: "S01", title: "Store port: Post, Read, Channels and Inbox", labels: area("store"), by: capBS, history: []demoEvent{
		{at: 50 * hr, typ: "created", by: capBS},
		{at: 49 * hr, typ: "claimed", by: trpBS, until: -48*hr - 45*mi},
		{at: 21 * hr, typ: "completed", by: trpBS, note: "Port frozen: threads one level deep, ReplyTo is quote-only"},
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
	{mission: "holotable-comms", step: "S04", title: "Inbox, tags, and follows", labels: area("ui"), by: capHC, history: []demoEvent{
		{at: 26*hr - 3*mi, typ: "created", by: capHC, needs: []string{"holotable-comms/S02", "holotable-comms/S03"}},
		{at: 2 * mi, typ: "retrying", by: capHC, note: "Starting a new sortie"},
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
		{at: 4 * hr, typ: "stopped", by: human, note: "Waiting for inbox --wait in bus-store S04"},
	}},
}

// demoMoves are the live changes Advance applies, in order.
var demoMoves = []demoMove{
	{id: "dotfiles/ledger-to-bus/S01", event: BoardEvent{Type: "claimed", By: capLB}, lease: 15 * mi},
	{id: "dotfiles/bus-store/S03", event: BoardEvent{Type: "completed", By: trpBS, Note: "Judge approved; --mark now advances each channel's read position"}},
	{id: "dotfiles/holotable-comms/S03", event: BoardEvent{Type: "claimed", By: trpHT2}, lease: 10 * mi},
	{id: "dotfiles/bus-store/S02", event: BoardEvent{Type: "unblocked", By: human}},
	{id: "dotfiles/bus-store/S02", event: BoardEvent{Type: "claimed", By: trpBS}, lease: 15 * mi},
	{id: "dotfiles/holotable-comms/S02", event: BoardEvent{Type: "completed", By: trpHT, Note: "Channel and thread panes follow Wait live; selection stays put"}},
}

// NewDemoBoard builds the demo task source as of at, linking each step to its
// thread root in threads (by full step id) where it has one.
func NewDemoBoard(at time.Time, threads map[string]int64) *DemoBoard {
	d := &DemoBoard{events: map[string][]BoardEvent{}, version: 1, changed: make(chan struct{}), script: slices.Clone(demoMoves)}
	for i, st := range demoSteps {
		id := demoRepo + "/" + st.mission + "/" + st.step
		t := &BoardStep{ID: id, Step: st.step, Title: st.title, Channel: "m/" + demoRepo + "/" + st.mission,
			Labels: st.labels, Owner: human, By: st.by, Thread: threads[id], Role: "trooper", Harness: "pi", Model: "gpt-6.2-sol"}
		if st.mission == "holotable-comms" {
			t.Harness, t.Model = "claude", "opus"
		}
		for _, e := range st.history {
			ev := BoardEvent{Type: e.typ, By: e.by, At: at.Add(-e.at), For: e.for_, Kind: e.kind, Note: e.note}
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
		d.steps = append(d.steps, t)
	}
	return d
}

// SeedDemoBoard builds the demo task source over a store seeded by SeedDemo,
// as of now.
func SeedDemoBoard(ctx context.Context, s bus.Store) (*DemoBoard, error) {
	threads, err := demoThreads(ctx, s)
	if err != nil {
		return nil, err
	}
	return NewDemoBoard(time.Now(), threads), nil
}

// demoThreads links each demo step to the root in its mission channel
// labelled step=SNN that has the most replies.
func demoThreads(ctx context.Context, s bus.Store) (map[string]int64, error) {
	threads := map[string]int64{}
	for _, st := range demoSteps {
		ch := "m/" + demoRepo + "/" + st.mission
		msgs, err := s.Read(ctx, bus.ReadFilter{Channel: ch})
		if err != nil {
			return nil, fmt.Errorf("seed Board: %w", err)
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
func (d *DemoBoard) fold(t *BoardStep, e BoardEvent) {
	t.Update = e.Note
	if t.Update == "" {
		t.Update = e.Type
	}
	switch e.Type {
	case "created":
		t.Needs, t.For = e.Needs, e.For
		t.State = BoardReady
		if len(t.Needs) > 0 {
			t.State = BoardWaiting
		}
	case "assigned":
		t.For = e.For
	case "ready":
		if t.State == BoardWaiting {
			t.State = BoardReady
		}
	case "claimed":
		// Only from ready, as board's fold: a lapsed claim is expired first
		// (Apply records that), so the history says the lease ran out.
		if t.State == BoardReady {
			t.State, t.Epoch, t.Claim = BoardClaimed, t.Epoch+1, &BoardClaim{Actor: e.By, Until: e.Until}
			t.Actor, t.StartedAt, t.Machine = e.By, e.At, "mac"
			if t.Harness == "claude" {
				t.Machine = "linux"
			}
			if e.By == capLB {
				t.Role = "captain"
			}
		}
	case "renewed":
		if t.State == BoardClaimed {
			t.Claim.Until = e.Until
		}
	case "released", "expired":
		if t.State == BoardClaimed {
			t.State, t.Claim = BoardReady, nil
		}
	case "completed":
		if t.State == BoardClaimed {
			t.State, t.Claim, t.Result, t.FinishedAt = BoardCompleted, nil, e.Note, e.At
		}
	case "failed":
		if t.State == BoardClaimed {
			t.State, t.Claim, t.Reason = BoardFailed, nil, e.Note
		}
	case "blocked":
		if t.State == BoardWaiting || t.State == BoardReady || t.State == BoardClaimed {
			t.State, t.Claim, t.Blocked = BoardBlocked, nil, &BoardHold{Kind: e.Kind, Reason: e.Note}
		}
	case "unblocked":
		if t.State == BoardBlocked {
			t.State, t.Blocked = BoardReady, nil
			if d.unmet(t) {
				t.State = BoardWaiting
			}
		}
	case "stopped":
		t.State, t.Claim, t.Reason = BoardStopped, nil, e.Note
	case "retrying":
		t.State = BoardRetrying
	case "reopened":
		if t.State == BoardFailed {
			t.State, t.Reason = BoardReady, ""
		}
	}
}

// unmet reports whether a task it needs has not completed.
func (d *DemoBoard) unmet(t *BoardStep) bool {
	for _, n := range t.Needs {
		if need := d.find(n); need == nil || need.State != BoardCompleted {
			return true
		}
	}
	return false
}

func (d *DemoBoard) find(id string) *BoardStep {
	for _, t := range d.steps {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func cloneStep(t *BoardStep) BoardStep {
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
	return c
}

// List returns the tasks matching f, oldest first. A named state is matched
// as it is now.
func (d *DemoBoard) List(ctx context.Context, f BoardFilter) ([]BoardStep, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	var out []BoardStep
	for _, t := range d.steps {
		if f.Matches(*t, now) {
			out = append(out, cloneStep(t))
		}
	}
	slices.SortStableFunc(out, ByWritten)
	return out, nil
}

// Get returns one task and its events, oldest first.
func (d *DemoBoard) Get(ctx context.Context, id string) (BoardStep, []BoardEvent, error) {
	if err := ctx.Err(); err != nil {
		return BoardStep{}, nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.find(id)
	if t == nil {
		return BoardStep{}, nil, fmt.Errorf("no task %s", id)
	}
	return cloneStep(t), slices.Clone(d.events[id]), nil
}

// Wait blocks until the version is past after.
func (d *DemoBoard) Wait(ctx context.Context, after int64) (int64, error) {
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
func (d *DemoBoard) Apply(id string, e BoardEvent) error {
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
	if e.Type == "claimed" && t.State == BoardClaimed && t.Claim != nil && !t.Claim.Until.After(e.At) {
		expired := BoardEvent{Type: "expired", At: t.Claim.Until}
		d.fold(t, expired)
		d.events[id] = append(d.events[id], expired)
	}
	d.fold(t, e)
	d.events[id] = append(d.events[id], e)
	if t.State == BoardCompleted {
		for _, w := range d.steps {
			if w.State == BoardWaiting && slices.Contains(w.Needs, id) && !d.unmet(w) {
				ready := BoardEvent{Type: "ready", At: e.At}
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
func (d *DemoBoard) Advance(now time.Time) bool {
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
func (d *DemoBoard) Run(ctx context.Context, every time.Duration) {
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
