package fakes

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/tokenstore"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/token"
)

const TestToken = "offline-test-token-4f2c9a1b7e"

type Clock struct {
	mu sync.Mutex
	t  time.Time
}

func NewClock() *Clock {
	return &Clock{t: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)}
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type IDs struct {
	mu sync.Mutex
	n  int
}

func (i *IDs) NewID(prefix string) string {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.n++
	return fmt.Sprintf("%s-%04d", prefix, i.n)
}

type Logger struct {
	mu    sync.Mutex
	lines []string
}

func (l *Logger) Info(msg string, kv ...any) { l.record("INFO", msg, kv...) }

func (l *Logger) Warn(msg string, kv ...any) { l.record("WARN", msg, kv...) }

func (l *Logger) Error(msg string, kv ...any) { l.record("ERROR", msg, kv...) }

func (l *Logger) record(level, msg string, kv ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf("%s %s %v", level, msg, kv))
}

func (l *Logger) Lines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

type Orchestrator struct {
	mu          sync.Mutex
	starts      map[string]int
	views       map[string]ports.JobView
	order       []string
	deleteSpecs []ports.DeleteHostSpec
	startErr    error
}

func NewOrchestrator() *Orchestrator {
	return &Orchestrator{
		starts: map[string]int{},
		views:  map[string]ports.JobView{},
	}
}

var _ ports.JobOrchestrator = (*Orchestrator)(nil)

func (o *Orchestrator) FailStarts(err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.startErr = err
}

func (o *Orchestrator) StartCreateHost(_ context.Context, spec ports.CreateHostSpec) (ports.JobRef, error) {
	return o.start("create", spec.JobID, spec.HostID, domain.JobKindCreate, domain.StageQueued, domain.JobQueued)
}

func (o *Orchestrator) StartDeleteHost(_ context.Context, spec ports.DeleteHostSpec) (ports.JobRef, error) {
	o.mu.Lock()
	o.deleteSpecs = append(o.deleteSpecs, spec)
	o.mu.Unlock()
	return o.start("delete", spec.JobID, spec.HostID, domain.JobKindDelete, domain.StageQueued, domain.JobQueued)
}

func (o *Orchestrator) DeleteSpecs() []ports.DeleteHostSpec {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]ports.DeleteHostSpec(nil), o.deleteSpecs...)
}

func (o *Orchestrator) start(_ string, jobID, hostID string, kind domain.JobKind, stage domain.Stage, state domain.JobState) (ports.JobRef, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.startErr != nil {
		return ports.JobRef{}, o.startErr
	}
	o.starts[jobID]++
	o.order = append(o.order, jobID)
	o.views[jobID] = ports.JobView{
		JobID:     jobID,
		HostID:    hostID,
		Kind:      kind,
		State:     state,
		Stage:     stage,
		CreatedAt: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC),
		RunID:     "run-" + jobID,
	}
	return ports.JobRef{JobID: jobID, HostID: hostID, RunID: "run-" + jobID}, nil
}

func (o *Orchestrator) DescribeJob(_ context.Context, handle ports.JobHandle) (ports.JobView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	view, ok := o.views[handle.JobID]
	if !ok {
		return ports.JobView{}, domain.ErrNotFound
	}
	return view, nil
}

func (o *Orchestrator) SetJob(view ports.JobView) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.views[view.JobID] = view
}

func (o *Orchestrator) StartCount(jobID string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.starts[jobID]
}

func (o *Orchestrator) TotalStarts() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	total := 0
	for _, count := range o.starts {
		total += count
	}
	return total
}

func TokenStore(t interface{ Fatalf(string, ...any) }) *tokenstore.File {
	store, err := tokenstore.New([]tokenstore.Client{
		{
			ClientID:    "test-client",
			TokenSHA256: token.Digest(TestToken),
			Description: "offline test client",
		},
		{
			ClientID:    "other-client",
			TokenSHA256: token.Digest(OtherToken),
			Description: "second offline client",
		},
		{
			ClientID:    "revoked-client",
			TokenSHA256: token.Digest(RevokedToken),
			Description: "revoked offline client",
			Revoked:     true,
		},
	})
	if err != nil {
		t.Fatalf("build token store: %v", err)
	}
	return store
}

const OtherToken = "offline-other-token-77cd0e15a9"

const RevokedToken = "offline-revoked-token-1a2b3c4d5e"
