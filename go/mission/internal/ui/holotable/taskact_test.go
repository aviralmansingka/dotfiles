package holotable

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/domain/mission"
)

type fakeTaskRunner struct {
	calls []string
	err   error
}

func (f *fakeTaskRunner) Run(actor string, argv ...string) error {
	for i, a := range argv {
		if i > 0 && argv[i-1] == "--event-id" {
			argv[i] = "ID"
		} else if strings.Contains(a, " ") {
			argv[i] = "'" + a + "'"
		}
	}
	f.calls = append(f.calls, actor+": "+strings.Join(argv, " "))
	return f.err
}

func cardOf(t *testing.T, task Task, actor string) (*Model, *fakeTaskRunner) {
	t.Helper()
	at := time.Now().Truncate(time.Second)
	pinNow(t, at)
	r := &fakeTaskRunner{}
	src := &rawTasks{DemoTasks: &DemoTasks{changed: make(chan struct{}), version: 1}, task: task}
	m := open(t, tempStore(t), actor, 160, 45, WithTasks(src), WithTaskRunner(r))
	press(m, "gt", "9", "enter")
	if !m.detail.loaded {
		t.Fatalf("no card for %s:\n%s", task.ID, strings.Join(plain(m), "\n"))
	}
	return m, r
}

func TestTaskKeysRunTheirCommands(t *testing.T) {
	at := time.Now().Truncate(time.Second)
	const captain, trooper = "aviral/captain-ship", "aviral/trooper-ship-1"
	base := Task{ID: "r/ship/S02", Step: "S02", Title: "Ship", Channel: "m/r/ship"}
	ready := base
	ready.State, ready.Allows = TaskReady, []mission.Action{"claim", "cancel"}
	tried := base
	tried.State, tried.Allows = TaskReady, []mission.Action{"claim", "retry", "cancel"}
	claimed := base
	claimed.State, claimed.Run, claimed.Claim, claimed.Allows = TaskClaimed, "run-1", &TaskClaim{Actor: "trooper-ship-1", Until: at.Add(time.Hour)}, []mission.Action{"claim", "retry", "cancel"}
	stuck := claimed
	stuck.State, stuck.Blocked = TaskBlocked, &TaskHold{Kind: "needs_input", Reason: "Which port?"}
	stopped := claimed
	stopped.State, stopped.Blocked, stopped.Allows = TaskBlocked, &TaskHold{Kind: "stopped"}, []mission.Action{"resume", "cancel"}
	review := base
	review.State, review.Checkpoint, review.Blocked, review.Allows = TaskBlocked, "C01", &TaskHold{Kind: "review", Reason: "Ship it?"}, []mission.Action{"accept", "retry", "cancel"}
	failed := base
	failed.State, failed.Allows = TaskFailed, []mission.Action{"reopen"}
	canceled := failed
	canceled.State = TaskCanceled

	for _, c := range []struct {
		name  string
		task  Task
		actor string
		keys  []string
		call  string
		flash string
	}{
		{"claim", ready, trooper, []string{"c"}, "claim r/ship S02 --agent trooper-ship-1", "S02 claimed"},
		{"release", claimed, captain, []string{"r", "wedged", "enter"}, "release r/ship S02 --attempt run-1 --note wedged", "S02 released"},
		{"release without a note", claimed, captain, []string{"r", "enter"}, "release r/ship S02 --attempt run-1", "S02 released"},
		{"renew", claimed, trooper, []string{"n"}, "heartbeat r/ship --attempt run-1", "S02 lease renewed"},
		{"block", claimed, trooper, []string{"b", "port?", "enter"}, "progress r/ship --attempt run-1 --actor trooper-ship-1 --status needs-input --event-id ID --summary 'Blocked for a person' --blocker port?", "S02 blocked"},
		{"unblock", stuck, trooper, []string{"u", "8080", "enter"}, "progress r/ship --attempt run-1 --actor trooper-ship-1 --status working --event-id ID --summary 8080", "S02 unblocked"},
		{"accept", review, DemoUser, []string{"u", "read", "enter"}, "accept r/ship C01 --note read", "C01 accepted"},
		{"resume", stopped, DemoUser, []string{"u"}, "resume r/ship", "r/ship resumed"},
		{"send back", review, DemoUser, []string{"R", "redo", "enter"}, "retry r/ship S02 --note redo", "S02 started over"},
		{"retry", tried, DemoUser, []string{"R", "redo", "enter"}, "retry r/ship S02 --note redo", "S02 started over"},
		{"reopen", failed, DemoUser, []string{"R", "enter"}, "reopen r/ship", "r/ship reopened"},
		{"reopen from scratch", canceled, DemoUser, []string{"R", "scratch", "enter"}, "reopen r/ship --from scratch", "r/ship reopened"},
		{"cancel", ready, DemoUser, []string{"X", "stale", "enter"}, "cancel r/ship --note stale", "r/ship canceled"},

		{"esc runs nothing", ready, DemoUser, []string{"X", "stale", "esc"}, "", ""},
		{"a missing note runs nothing", ready, DemoUser, []string{"X", "enter"}, "", "it needs a note; nothing was run"},
		{"the general does not claim", ready, DemoUser, []string{"c"}, "", "may not claim; only the captain or trooper may"},
		{"a trooper does not cancel", ready, trooper, []string{"X"}, "", "may not cancel the mission; only the general may"},
		{"only the holder renews", claimed, captain, []string{"n"}, "", "n does nothing here: S02 is claimed"},
		{"a live claim is not retried", claimed, DemoUser, []string{"R"}, "", "R does nothing here: S02 is claimed"},
		{"keys that were removed do nothing", claimed, trooper, []string{"C", "f", "a", "p"}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, r := cardOf(t, c.task, c.actor)
			for _, k := range c.keys {
				press(m, k)
			}
			want := []string(nil)
			if c.call != "" {
				want = []string{c.actor + ": " + c.call}
			}
			if !slices.Equal(r.calls, want) {
				t.Fatalf("ran %q, want %q", r.calls, want)
			}
			if !strings.Contains(statusRow(m), c.flash) {
				t.Fatalf("status %q lacks %q", statusRow(m), c.flash)
			}
			if m.mode != ModeNormal || m.taskBusy {
				t.Fatalf("left in mode %v, busy %v", m.mode, m.taskBusy)
			}
		})
	}
}

func TestTaskKeyShowsTheCommandsError(t *testing.T) {
	task := Task{ID: "r/ship/S02", Step: "S02", Title: "Ship", Channel: "m/r/ship", State: TaskReady, Allows: []mission.Action{"claim"}}
	m, r := cardOf(t, task, "aviral/captain-ship")
	r.err = errors.New("S02 is held by run-9;\n  mission open r/ship S02")
	press(m, "c")
	if !strings.Contains(statusRow(m), "S02 is held by run-9; mission open r/ship S02") {
		t.Fatalf("status %q", statusRow(m))
	}
}

func TestTaskCardListsOnlyTheActorsKeys(t *testing.T) {
	task := Task{ID: "r/ship/S02", Step: "S02", Title: "Ship", Channel: "m/r/ship", State: TaskReady, Allows: []mission.Action{"claim", "retry", "cancel"}}
	for actor, want := range map[string][]action{DemoUser: {actReopen, actCancel}, "aviral/captain-ship": {actClaim, actReopen}, "aviral/trooper-ship-1": {actClaim}, "aviral/stranger": nil} {
		m, _ := cardOf(t, task, actor)
		var got []action
		for _, mv := range m.offered(m.detail.task) {
			got = append(got, mv.act)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s is offered %v, want %v", actor, got, want)
		}
	}
}

func TestTaskKeyNeedsAnOpenCard(t *testing.T) {
	m, _, _ := tasksAt(t, 160, 45)
	press(m, "X")
	if m.mode != ModeNormal || !strings.Contains(statusRow(m), "open the step with enter") {
		t.Fatalf("mode %v, status %q", m.mode, statusRow(m))
	}
}

type rawTasks struct {
	*DemoTasks
	task Task
}

func (r *rawTasks) List(context.Context, TaskFilter) ([]Task, error) { return []Task{r.task}, nil }

func (r *rawTasks) Get(context.Context, string) (Task, []TaskEvent, error) { return r.task, nil, nil }

func TestTaskNoteAndResultShowOnAPhone(t *testing.T) {
	task := Task{ID: "r/ship/S02", Step: "S02", Title: "Ship", Channel: "m/r/ship", State: TaskReady, Allows: []mission.Action{"cancel"}}
	m, r := cardOf(t, task, DemoUser)
	r.err = errors.New("the bus is away")
	for _, size := range [][2]int{{50, 30}, {40, 20}, {160, 45}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		press(m, "X", "stale")
		if s := strings.Join(plain(m), "\n"); !strings.Contains(s, "cancel the mission · stale") {
			t.Fatalf("%v hides the note:\n%s", size, s)
		}
		assertFrame(t, m, size[0], size[1])
		press(m, "enter")
		if s := strings.Join(plain(m), "\n"); !strings.Contains(s, "the bus is away") {
			t.Fatalf("%v hides the result:\n%s", size, s)
		}
		assertFrame(t, m, size[0], size[1])
	}
}
