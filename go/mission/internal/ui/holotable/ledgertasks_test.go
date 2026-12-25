package holotable

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/app/tasks"
)

const longMission = "sandbox/pi-writes-a-greeting-and-reads-it-back-through-the-harness"

func ledgerMissions(at time.Time) *DemoTasks {
	step := func(handle, id, title string, st tasks.State, note, harness string) *Task {
		t := tasks.Task{ID: handle + "/" + id, Step: id, Title: title, Channel: "m/" + handle, State: st,
			Labels: map[string]string{"harness": harness}, CreatedAt: at.Add(-time.Hour)}
		if st == tasks.Completed {
			t.Result = note
		} else {
			t.Reason = note
		}
		v := fromLedger(t)
		return &v
	}
	return &DemoTasks{tasks: []*Task{
		step("sandbox/harness-smoke", "S01", "Probe each harness binary", tasks.Completed, "claude, codex and pi answer --help", "codex"),
		step("sandbox/harness-smoke", "S02", "Claim and heartbeat a step", tasks.Completed, "claim held 18m on 36 heartbeats", "codex"),
		step("sandbox/harness-smoke", "S03", "Run a step end to end with Codex", tasks.Ready, "", "codex"),
		step("sandbox/flaky-check", "S01", "Reproduce the flake", tasks.Failed, "TestLease passed 200 runs; no flake reproduced", "codex"),
		step(longMission, "S01", "Pi writes a greeting", tasks.Completed, "greeting.txt says hello from pi", "pi"),
		step(longMission, "S02", "Pi reads the greeting back", tasks.Canceled, "superseded by harness-smoke", "pi"),
	}, events: map[string][]TaskEvent{}, version: 1, changed: make(chan struct{})}
}

func toTab(m *Model, tab string) {
	for range taskTabs {
		if m.Location() == "tasks · "+tab {
			return
		}
		press(m, "l")
	}
}

func missionTab(t *testing.T, m *Model, tab string) ([]string, []int, string) {
	t.Helper()
	toTab(m, tab)
	if m.Location() != "tasks · "+tab {
		t.Fatalf("opened %s, want tab %s", m.Location(), tab)
	}
	w := m.mainVP.Width()
	lines, starts, _, _ := m.taskLines(w)
	for i := range lines {
		lines[i] = ansi.Strip(lines[i])
	}
	return lines, starts, ansi.Strip(m.taskHeadLine(w))
}

func TestEveryTaskTabNamesTheMission(t *testing.T) {
	at := time.Now().Truncate(time.Second)
	pinNow(t, at)
	for _, size := range [][2]int{{130, 40}, {160, 45}} {
		m := open(t, tempStore(t), DemoUser, size[0], size[1], WithTasks(ledgerMissions(at)))
		press(m, "gt")
		for _, tab := range []string{"open", "completed", "failed", "canceled", "all"} {
			lines, starts, head := missionTab(t, m, tab)
			assertFrame(t, m, size[0], size[1])
			if !m.taskCols.wide || !strings.Contains(head, "channel") || m.taskCols.title < titleRoom {
				t.Fatalf("%dx%d %s: a %d-column list has no channel column:\n%s\n%s", size[0], size[1], tab, m.mainVP.Width(), head, strings.Join(lines, "\n"))
			}
			if len(starts) == 0 {
				t.Fatalf("%dx%d %s: no rows", size[0], size[1], tab)
			}
			col := utf8.RuneCountInString(head[:strings.Index(head, "channel")])
			for i, task := range m.taskRows {
				first := []rune(lines[starts[i]])
				cell := strings.Fields(string(first[col:]))[0]
				want := "#" + channelName(task.Channel)
				cut := strings.TrimSuffix(cell, "…")
				if cell != want && (cut == cell || !strings.HasPrefix(want, cut)) {
					t.Fatalf("%dx%d %s: %s shows %q under channel, want %q:\n%s\n%s", size[0], size[1], tab, task.ID, cell, want, head, string(first))
				}
				if n := utf8.RuneCountInString(cell); n < min(len(want), whereFloor) {
					t.Fatalf("%dx%d %s: %s's mission is cut to %q", size[0], size[1], tab, task.ID, cell)
				}
				if title := ansi.Truncate(task.Step+" "+task.Title, m.taskCols.title, "…"); !strings.Contains(string(first), title) {
					t.Fatalf("%dx%d %s: the title is not %q: %q", size[0], size[1], tab, title, string(first))
				}
			}
		}
	}
}

func TestNarrowTaskTabsDropTheMissionAsOpenDoes(t *testing.T) {
	at := time.Now().Truncate(time.Second)
	pinNow(t, at)
	for _, size := range [][2]int{{50, 30}, {72, 30}} {
		m := open(t, tempStore(t), DemoUser, size[0], size[1], WithTasks(ledgerMissions(at)))
		press(m, "gt")
		_, _, openHead := missionTab(t, m, "open")
		lines, starts, head := missionTab(t, m, "completed")
		assertFrame(t, m, size[0], size[1])
		if m.taskCols.wide || head != openHead || strings.Contains(head, "channel") || len(starts) != 3 {
			t.Fatalf("%dx%d: completed is not laid out as open is:\n%s\n%s\n%s", size[0], size[1], openHead, head, strings.Join(lines, "\n"))
		}
		for i, task := range m.taskRows {
			first, second := lines[starts[i]], lines[starts[i]+1]
			if strings.Contains(first+second, "#") {
				t.Fatalf("%dx%d: a narrow row keeps the channel:\n%s\n%s", size[0], size[1], first, second)
			}
			if title := ansi.Truncate(task.Step+" "+task.Title, 20, ""); !strings.Contains(first, title) ||
				!strings.HasSuffix(strings.TrimRight(first, " "), " "+ago(task.CreatedAt, at)) {
				t.Fatalf("%dx%d: the first row is not the title and age: %q", size[0], size[1], first)
			}
			if !strings.Contains(second, "harness="+task.Labels["harness"]) || !strings.Contains(second, strings.Fields(task.Result)[0]) {
				t.Fatalf("%dx%d: the second row is not the tags and the result: %q", size[0], size[1], second)
			}
		}
	}
}

type brokenTasks struct{ broken *atomic.Bool }

func (b brokenTasks) List(context.Context, TaskFilter) ([]Task, error) {
	if b.broken.Load() {
		return nil, errors.New("mission busy-vault: edit_pending")
	}
	return nil, nil
}

func (brokenTasks) Get(context.Context, string) (Task, []TaskEvent, error) {
	return Task{}, nil, errors.New("mission busy-vault: edit_pending")
}

func (brokenTasks) Wait(ctx context.Context, _ int64) (int64, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

func TestTasksHeaderTellsTheSourceApart(t *testing.T) {
	t.Parallel()
	broke := &atomic.Bool{}
	screen := func(opts ...Option) string {
		broke.Store(false)
		m := open(t, tempStore(t), DemoUser, 120, 30, opts...)
		broke.Store(true)
		press(m, "gt")
		return strings.Join(plain(m), "\n")
	}
	working := &DemoTasks{events: map[string][]TaskEvent{}, version: 1, changed: make(chan struct{})}
	live := screen(WithTasks(working))
	if !strings.Contains(live, "● live") || strings.Contains(live, "reconnecting") {
		t.Fatalf("a working source is live:\n%s", live)
	}
	broken := screen(WithTasks(brokenTasks{broke}))
	if !strings.Contains(broken, "● reconnecting") || strings.Contains(broken, "● live") {
		t.Fatalf("a failing source reconnects:\n%s", broken)
	}
	if !strings.Contains(broken, "edit_pending") {
		t.Fatalf("a failing source shows its error:\n%s", broken)
	}
	none := screen(WithoutTasks("no missions ledger on this machine"))
	if strings.Contains(none, "●") || strings.Contains(none, "reconnecting") || strings.Contains(none, "--demo") {
		t.Fatalf("no ledger shows no live dot:\n%s", none)
	}
	if !strings.Contains(none, "no missions ledger on this machine") {
		t.Fatalf("no ledger says so:\n%s", none)
	}
	bare := screen()
	if strings.Contains(bare, "●") || strings.Contains(bare, "--demo") {
		t.Fatalf("no source shows no live dot:\n%s", bare)
	}
}
