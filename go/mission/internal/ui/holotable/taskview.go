package holotable

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

// Option configures a Model.
type Option func(*Model)

// WithTasks gives the tasks view its source.
func WithTasks(src TaskSource) Option { return func(m *Model) { m.tasksSrc = src } }

// stubbed is what a task action says in the prototype.
const stubbed = "prototype: actions arrive in holotable-tasks"

// chip is one removable filter: a token's key and value.
type chip struct{ key, val string }

// taskDetail is the task the right pane shows, with its events, and the
// pane's scroll.
type taskDetail struct {
	id     string
	task   Task
	events []TaskEvent
	loaded bool
	off    int
}

type (
	tasksMsg struct {
		seq   int
		tasks []Task // the chips' matches, every state
		all   []Task // every task
		err   error
	}
	detailMsg struct {
		seq    int
		id     string
		task   Task
		events []TaskEvent
		err    error
	}
	taskLiveMsg struct {
		version int64
		err     error
	}
	taskLiveRetryMsg struct{}
	// taskTickMsg is the countdown's one-second tick.
	taskTickMsg struct{}
)

// taskFilter is the view's filter from its chips, in every state.
func (m *Model) taskFilter() TaskFilter {
	f := TaskFilter{State: "all"}
	for _, c := range m.taskChips {
		switch c.key {
		case "channel":
			f.Channel = c.val
		case "label":
			f.Labels = append(f.Labels, c.val)
		case "owner":
			f.Owner = c.val
		case "for":
			f.For = c.val
		}
	}
	return f
}

// loadTasks reads the chips' tasks and every task, for the sidebar count.
func (m *Model) loadTasks() tea.Cmd {
	if m.tasksSrc == nil {
		return nil
	}
	m.seq++
	ctx, src, f, seq := m.ctx, m.tasksSrc, m.taskFilter(), m.seq
	return func() tea.Msg {
		tasks, err := src.List(ctx, f)
		if err != nil {
			return tasksMsg{seq: seq, err: err}
		}
		all, err := src.List(ctx, TaskFilter{State: "all"})
		return tasksMsg{seq: seq, tasks: tasks, all: all, err: err}
	}
}

// watchTasks waits for the source to change past the last version seen.
func (m *Model) watchTasks() tea.Cmd {
	if !m.live || m.tasksSrc == nil {
		return nil
	}
	ctx, src, after := m.ctx, m.tasksSrc, m.tasksVersion
	return func() tea.Msg {
		v, err := src.Wait(ctx, after)
		return taskLiveMsg{version: v, err: err}
	}
}

// loadDetail reads the selected task and its events for the right pane.
func (m *Model) loadDetail() tea.Cmd {
	if !m.threadOpen || m.tasksSrc == nil || len(m.taskRows) == 0 {
		return nil
	}
	id := m.taskRows[m.mainCur].ID
	if id != m.detail.id {
		m.detail = taskDetail{id: id}
	}
	return m.readDetail()
}

func (m *Model) readDetail() tea.Cmd {
	if m.detail.id == "" || m.tasksSrc == nil {
		return nil
	}
	m.seq++
	ctx, src, id, seq := m.ctx, m.tasksSrc, m.detail.id, m.seq
	return func() tea.Msg {
		t, evs, err := src.Get(ctx, id)
		return detailMsg{seq: seq, id: id, task: t, events: evs, err: err}
	}
}

// updateTasks handles the tasks view's messages; ok reports it took msg.
func (m *Model) updateTasks(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case tasksMsg:
		if v.seq < m.tasksSeqDone {
			return nil, true // an older answer that finished late
		}
		m.tasksSeqDone = v.seq
		m.errs[srcTasks] = v.err
		if v.err != nil {
			return nil, true
		}
		m.tasks, m.allTasks, m.tasksLoaded = v.tasks, v.all, true
		m.rebuildSide()
		return nil, true
	case detailMsg:
		if v.id != m.detail.id || v.seq < m.detailSeqDone {
			return nil, true
		}
		m.detailSeqDone = v.seq
		m.errs[srcDetail] = v.err
		if v.err == nil {
			m.detail.task, m.detail.events, m.detail.loaded = v.task, v.events, true
		}
		return nil, true
	case taskLiveMsg:
		if v.err != nil {
			if m.ctx.Err() != nil || errors.Is(v.err, context.Canceled) {
				return nil, true
			}
			m.errs[srcTasks] = v.err
			return tea.Tick(liveRetry, func(time.Time) tea.Msg { return taskLiveRetryMsg{} }), true
		}
		m.tasksVersion = max(m.tasksVersion, v.version)
		return tea.Batch(m.loadTasks(), m.readDetail(), m.watchTasks()), true
	case taskLiveRetryMsg:
		return m.watchTasks(), true
	case taskTickMsg:
		m.ticking = false // startTick schedules the next one while visible
		return nil, true
	}
	return nil, false
}

// tasksVisible reports whether the tasks view is on screen.
func (m *Model) tasksVisible() bool {
	return m.opened && m.view.kind == entryTasks && m.watching()
}

// startTick schedules the countdown's one tick, only while the tasks view is
// visible and none is pending.
func (m *Model) startTick() tea.Cmd {
	if m.ticking || !m.tasksVisible() || m.tick == nil {
		return nil
	}
	m.ticking = true
	return m.tick(time.Second, func(time.Time) tea.Msg { return taskTickMsg{} })
}

// openTaskCount is board's sidebar count: open tasks, once they are loaded.
func (m *Model) openTaskCount() int {
	if !m.tasksLoaded {
		return 0
	}
	n := 0
	for _, t := range m.allTasks {
		if slices.Contains(openStates, t.State) {
			n++
		}
	}
	return n
}

// syncTaskRows applies the tab to the loaded tasks as of now, keeping the
// selected task selected while it is listed.
func (m *Model) syncTaskRows() {
	at := m.at
	f := TaskFilter{State: taskTabs[m.taskTab]}
	m.taskRows = m.taskRows[:0]
	for _, t := range m.tasks {
		if taskMatches(t, f, at) {
			m.taskRows = append(m.taskRows, t)
		}
	}
	if len(m.taskRows) == 0 {
		m.mainCur = 0
		return
	}
	for i, t := range m.taskRows {
		if t.ID == m.taskSel {
			m.mainCur = i
			return
		}
	}
	m.mainCur = clampMove(m.mainCur, 0, len(m.taskRows))
	m.taskSel = m.taskRows[m.mainCur].ID
}

func (m *Model) moveTask(delta int) tea.Cmd {
	if len(m.taskRows) == 0 {
		return nil
	}
	before := m.mainCur
	m.mainCur = clampMove(m.mainCur, delta, len(m.taskRows))
	m.taskSel = m.taskRows[m.mainCur].ID
	if m.mainCur != before {
		return m.loadDetail()
	}
	return nil
}

// setView switches the main pane's view. Moving into or out of the tasks
// view closes the right pane, whose content differs between them.
func (m *Model) setView(v view) {
	if (v.kind == entryTasks) != (m.view.kind == entryTasks) && m.threadOpen {
		m.threadOpen = false
		m.thread, m.threadID, m.detail = nil, 0, taskDetail{}
	}
	if !m.threadOpen && m.focus == PaneThread {
		m.focus = PaneMain
	}
	if v.kind == entryTasks && m.view.kind != entryTasks {
		m.mainCur = 0 // another view's cursor; the selected task's id wins
	}
	m.view = v
	m.mode = ModeNormal
	m.filter.Blur()
}

// goView opens a view with the main pane focused.
func (m *Model) goView(v view) tea.Cmd {
	m.focus = PaneMain
	if m.view == v && m.opened {
		return nil
	}
	return m.openView(v)
}

// setTab picks a state tab, wrapping around.
func (m *Model) setTab(i int) {
	if m.view.kind != entryTasks {
		return
	}
	n := len(taskTabs)
	m.taskTab = ((i % n) + n) % n
	m.mainCur = 0
	m.taskSel = ""
}

// filterKeys are the tokens each view's / filter takes.
var filterKeys = map[entryKind][]string{
	entryTasks:    {"channel", "label", "owner", "for"},
	entryActivity: {"from", "label", "text"},
}

// startFilter opens the / input on the composer row.
func (m *Model) startFilter() tea.Cmd {
	keys, ok := filterKeys[m.view.kind]
	if !ok {
		m.flash = "/ filters tasks and activity"
		return nil
	}
	m.mode, m.focus = ModeFilter, PaneMain
	m.filter.Reset()
	m.filter.Placeholder = strings.Join(keys, ": ") + ":"
	return m.filter.Focus()
}

func (m *Model) filterKey(msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case key.Matches(msg, binding(actQuit).Binding):
		return tea.Quit
	case key.Matches(msg, binding(actEscape).Binding):
		m.mode = ModeNormal
		m.filter.Blur()
		return nil
	case msg.Code == tea.KeyEnter:
		m.mode = ModeNormal
		m.filter.Blur()
		return m.applyFilter(m.filter.Value())
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	return cmd
}

// applyFilter turns tokens into chips. A key that takes one value replaces
// its chip; label adds one. In activity a bare word is text.
func (m *Model) applyFilter(input string) tea.Cmd {
	keys := filterKeys[m.view.kind]
	chips := m.taskChips
	if m.view.kind == entryActivity {
		chips = m.actChips
	}
	var bare []string
	for _, tok := range strings.Fields(input) {
		k, v, ok := strings.Cut(tok, ":")
		if !ok || !slices.Contains(keys, k) {
			if m.view.kind == entryActivity && !ok {
				bare = append(bare, tok)
				continue
			}
			m.flash = "filter by " + strings.Join(keys, ": ") + ":"
			return nil
		}
		if v == "" {
			continue
		}
		if m.view.kind == entryActivity && k == "label" && strings.Contains(v, "|") {
			m.flash = "activity takes one label value"
			return nil
		}
		chips = addChip(chips, chip{k, v})
	}
	if len(bare) > 0 {
		chips = addChip(chips, chip{"text", strings.Join(bare, " ")})
	}
	if m.view.kind == entryActivity {
		m.actChips = chips
	} else {
		m.taskChips = chips
		m.taskSel, m.mainCur = "", 0
	}
	return m.loadItems(false)
}

func addChip(chips []chip, c chip) []chip {
	if c.key != "label" {
		chips = slices.DeleteFunc(slices.Clone(chips), func(o chip) bool { return o.key == c.key })
	} else if slices.Contains(chips, c) {
		return chips
	}
	return append(slices.Clone(chips), c)
}

// removeChip drops the view's last chip.
func (m *Model) removeChip() tea.Cmd {
	switch m.view.kind {
	case entryTasks:
		if len(m.taskChips) == 0 {
			return nil
		}
		m.taskChips = m.taskChips[:len(m.taskChips)-1]
	case entryActivity:
		if len(m.actChips) == 0 {
			return nil
		}
		m.actChips = m.actChips[:len(m.actChips)-1]
	default:
		return nil
	}
	return m.loadItems(false)
}

// chipText is how a chip reads, in board's words.
func chipText(c chip) string {
	switch c.key {
	case "channel":
		return "in #" + c.val
	case "label":
		k, v, ok := strings.Cut(c.val, "=")
		if !ok {
			return "has " + k
		}
		return k + "=" + strings.ReplaceAll(v, "|", " or ")
	case "text":
		return "“" + c.val + "”"
	}
	return c.key + " " + c.val
}

// goLink follows o: from a task, its thread; from an activity message, its
// channel, with the thread open for a reply.
func (m *Model) goLink() tea.Cmd {
	switch m.view.kind {
	case entryTasks:
		t, ok := m.linkTask()
		if !ok {
			return nil
		}
		if t.Thread == 0 {
			m.flash = "no thread for " + t.Step + " yet"
			return nil
		}
		m.wantSel, m.wantOpen = t.Thread, true
		return m.openView(view{kind: entryChannel, path: t.Channel})
	case entryActivity:
		if len(m.items) == 0 {
			return nil
		}
		msg := m.items[m.mainCur].msg
		m.wantSel, m.wantOpen = msg.ID, false
		if msg.Re != 0 {
			m.wantSel, m.wantOpen = msg.Re, true
		}
		m.focus = PaneMain
		return m.openView(view{kind: entryChannel, path: msg.Channel})
	}
	return nil
}

// linkTask is the task o and the actions apply to: the open detail, else the
// selected row.
func (m *Model) linkTask() (Task, bool) {
	if m.threadOpen && m.detail.loaded {
		return m.detail.task, true
	}
	if len(m.taskRows) > 0 {
		return m.taskRows[m.mainCur], true
	}
	return Task{}, false
}

// taskAction flashes the stub for an action board would offer on the open
// task; others are not offered.
func (m *Model) taskAction(act action) {
	if m.view.kind != entryTasks || !m.threadOpen || !m.detail.loaded {
		return
	}
	for _, a := range m.offered(m.detail.task) {
		if a.act == act {
			m.flash = stubbed
			return
		}
	}
	m.flash = binding(act).Help().Desc + " is not offered for this task"
}

// offer is one action on the task card.
type offer struct {
	act     action
	primary bool
	danger  bool
}

// offered lists board's actions for t, primaries first, then the menu.
func (m *Model) offered(t Task) []offer {
	mv := movesFor(t, m.actor, m.at)
	var out []offer
	add := func(on bool, a action, primary, danger bool) {
		if on {
			out = append(out, offer{a, primary, danger})
		}
	}
	add(mv.claim, actClaim, true, false)
	add(mv.held, actComplete, true, false)
	add(mv.held, actRelease, false, false)
	add(mv.unblock, actUnblock, true, false)
	add(mv.reopen, actReopen, true, false)
	add(mv.held, actRenew, false, false)
	add(mv.held, actFail, false, false)
	add(mv.held || mv.hold, actBlock, false, false)
	add(mv.assign, actAssign, false, false)
	add(mv.pool, actPool, false, false)
	add(mv.cancel, actCancel, false, true)
	return out
}
