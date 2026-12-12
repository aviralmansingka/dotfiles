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

// WithBoard gives the Board its source.
func WithBoard(src BoardSource) Option { return func(m *Model) { m.boardSrc = src } }

// elsewhereHint is board's hint on a claim the viewer holds, but not here.
const elsewhereHint = "Yours, but not from this holotable: it's held until the lease ends."

// chip is one removable filter: a token's key and value.
type chip struct{ key, val string }

// boardDetail is the task the right pane shows, with its events, and the
// pane's scroll.
type boardDetail struct {
	id     string
	task   BoardStep
	events []BoardEvent
	loaded bool
	off    int
	logs   map[int]string
}

type (
	boardMsg struct {
		seq int
		all []BoardStep // every task
		err error
	}
	detailMsg struct {
		seq    int
		id     string
		task   BoardStep
		events []BoardEvent
		err    error
	}
	boardLiveMsg struct {
		version int64
		err     error
	}
	boardLiveRetryMsg struct{}
	// boardTickMsg is the countdown's one-second tick.
	boardTickMsg struct{}
)

// boardFilter is the view's filter from its chips, in every state.
func (m *Model) boardFilter() BoardFilter {
	var f BoardFilter
	for _, c := range m.boardChips {
		switch c.key {
		case "channel":
			f.Channel = c.val
		case "label":
			f.Labels = append(f.Labels, c.val)
		case "owner":
			f.Owner = c.val
		case "for":
			f.For = c.val
		case "role":
			f.Role = c.val
		case "harness":
			f.Harness = c.val
		case "group":
			f.Group = c.val
		}
	}
	return f
}

// loadBoard reads the chips' tasks and every task, for the sidebar count.
func (m *Model) loadBoard() tea.Cmd {
	if m.boardSrc == nil {
		return nil
	}
	m.seq++
	ctx, src, seq := m.ctx, m.boardSrc, m.seq
	return func() tea.Msg {
		all, err := src.List(ctx, BoardFilter{})
		return boardMsg{seq: seq, all: all, err: err}
	}
}

// watchBoard waits for the source to change past the last version seen.
func (m *Model) watchBoard() tea.Cmd {
	if !m.live || m.boardSrc == nil {
		return nil
	}
	ctx, src, after := m.ctx, m.boardSrc, m.boardVersion
	return func() tea.Msg {
		v, err := src.Wait(ctx, after)
		return boardLiveMsg{version: v, err: err}
	}
}

// loadDetail reads the selected task and its events for the right pane.
func (m *Model) loadDetail() tea.Cmd {
	if !m.threadOpen || m.boardSrc == nil || len(m.boardRows) == 0 {
		return nil
	}
	id := m.boardRows[m.mainCur].ID
	if id != m.detail.id {
		m.detail = boardDetail{id: id}
	}
	return m.readDetail()
}

func (m *Model) readDetail() tea.Cmd {
	if m.detail.id == "" || m.boardSrc == nil {
		return nil
	}
	m.seq++
	ctx, src, id, seq := m.ctx, m.boardSrc, m.detail.id, m.seq
	return func() tea.Msg {
		t, evs, err := src.Get(ctx, id)
		return detailMsg{seq: seq, id: id, task: t, events: evs, err: err}
	}
}

// updateBoard handles the Board's messages; ok reports it took msg.
func (m *Model) updateBoard(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case boardResultMsg:
		m.busy = false
		if m.actor == v.actor {
			m.result = v.text
		}
		return tea.Batch(m.loadBoard(), m.readDetail()), true
	case pagerDoneMsg:
		if v.err != nil {
			m.flash = "pager: " + v.err.Error()
		}
		return nil, true
	case tea.PasteMsg:
		if m.prompt != actNone {
			var cmd tea.Cmd
			m.filter, cmd = m.filter.Update(v)
			return cmd, true
		}
	case boardMsg:
		if v.seq < m.boardSeqDone {
			return nil, true // an older answer that finished late
		}
		m.boardSeqDone = v.seq
		m.errs[srcBoard] = v.err
		if v.err != nil {
			return nil, true
		}
		m.allSteps, m.boardLoaded = v.all, true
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
	case boardLiveMsg:
		if v.err != nil {
			if m.ctx.Err() != nil || errors.Is(v.err, context.Canceled) {
				return nil, true
			}
			m.errs[srcBoard] = v.err
			return tea.Tick(liveRetry, func(time.Time) tea.Msg { return boardLiveRetryMsg{} }), true
		}
		m.boardVersion = max(m.boardVersion, v.version)
		return tea.Batch(m.loadBoard(), m.readDetail(), m.watchBoard()), true
	case boardLiveRetryMsg:
		return m.watchBoard(), true
	case boardTickMsg:
		m.ticking = false // startTick schedules the next one while visible
		return nil, true
	}
	return nil, false
}

// boardVisible reports whether the Board is on screen.
func (m *Model) boardVisible() bool {
	return m.opened && m.view.kind == entryBoard && m.watching()
}

// startTick schedules the countdown's one tick, only while the Board is
// visible and none is pending.
func (m *Model) startTick() tea.Cmd {
	if m.ticking || !m.boardVisible() || m.tick == nil {
		return nil
	}
	m.ticking = true
	return m.tick(untilNextSecond(now()), func(time.Time) tea.Msg { return boardTickMsg{} })
}

// untilNextSecond is how long from t to the next wall-clock second, so each
// tick lands on a second boundary: a lapse shows on time and no second of a
// countdown is skipped. On a boundary it is a whole second.
func untilNextSecond(t time.Time) time.Duration {
	return t.Truncate(time.Second).Add(time.Second).Sub(t)
}

// openStepCount is board's sidebar count: open tasks, once they are loaded.
func (m *Model) openStepCount() int {
	if !m.boardLoaded {
		return 0
	}
	n := 0
	for _, t := range m.allSteps {
		if t.State != BoardCompleted && t.State != BoardFailed {
			n++
		}
	}
	return n
}

func (m *Model) syncBoardRows() {
	f := m.boardFilter()
	m.boardRows = m.boardRows[:0]
	for _, t := range m.allSteps {
		if f.Matches(t, m.at) {
			m.boardRows = append(m.boardRows, t)
		}
	}
	m.keepCardStep()
	slices.SortStableFunc(m.boardRows, func(a, b BoardStep) int {
		return slices.Index(boardOrder, stateNow(a, m.at)) - slices.Index(boardOrder, stateNow(b, m.at))
	})
	if len(m.boardRows) == 0 {
		m.mainCur = 0
		return
	}
	for i, t := range m.boardRows {
		if t.ID == m.boardSel {
			m.mainCur = i
			return
		}
	}
	m.mainCur = clampMove(m.mainCur, 0, len(m.boardRows))
	m.boardSel = m.boardRows[m.mainCur].ID
}

func (m *Model) keepCardStep() {
	id := m.detail.id
	m.boardOut = ""
	if !m.threadOpen || id == "" || slices.ContainsFunc(m.boardRows, func(t BoardStep) bool { return t.ID == id }) {
		return
	}
	t, ok := m.findStep(id)
	if !ok && m.detail.loaded {
		t, ok = m.detail.task, true
	}
	if !ok {
		return
	}
	m.boardOut, m.boardSel = id, id
	at, _ := slices.BinarySearchFunc(m.boardRows, t, ByWritten)
	m.boardRows = slices.Insert(m.boardRows, at, t)
}

func (m *Model) moveBoard(delta int) tea.Cmd {
	if len(m.boardRows) == 0 {
		return nil
	}
	before := m.mainCur
	m.mainCur = clampMove(m.mainCur, delta, len(m.boardRows))
	m.boardSel = m.boardRows[m.mainCur].ID
	if m.mainCur != before {
		return m.loadDetail()
	}
	return nil
}

// setView switches the main pane's view. Moving into or out of the Board closes the right pane, whose content differs between them.
func (m *Model) setView(v view) {
	if (v.kind == entryBoard) != (m.view.kind == entryBoard) && m.threadOpen {
		m.threadOpen = false
		m.thread, m.threadID, m.detail = nil, 0, boardDetail{}
	}
	if !m.threadOpen && m.focus == PaneThread {
		m.focus = PaneMain
	}
	if v.kind == entryBoard && m.view.kind != entryBoard {
		m.mainCur = 0 // another view's cursor; the selected task's id wins
	}
	if v != m.view {
		m.msgChips = nil // a filter belongs to the view it was set on
	}
	m.view = v
	m.backTo = nil
	m.engaged = false // a preview until the actor opens it
	m.mode, m.replying, m.comp, m.posted = ModeNormal, false, nil, 0
	m.composer.Blur()
	m.reply.Blur()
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

// filterKeys are the tokens the Board's / filter takes.
var filterKeys = []string{"channel", "label", "owner", "for", "role", "harness", "group"}

// startFilter opens the / input on the composer row.
func (m *Model) startFilter() tea.Cmd {
	keys := filterKeys
	if m.view.kind != entryBoard {
		keys = m.msgFilterKeys()
	}
	m.showMain()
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
		return m.clearMsgFilter()
	case msg.Code == tea.KeyEnter:
		m.mode = ModeNormal
		m.filter.Blur()
		if m.view.kind != entryBoard {
			return m.applyMsgFilter(m.filter.Value())
		}
		return m.applyFilter(m.filter.Value())
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	return cmd
}

// applyFilter turns tokens into chips. A key that takes one value replaces
// its chip; label adds one.
func (m *Model) applyFilter(input string) tea.Cmd {
	chips := m.boardChips
	for _, tok := range strings.Fields(input) {
		k, v, ok := strings.Cut(tok, ":")
		if !ok || !slices.Contains(filterKeys, k) {
			m.flash = "filter by " + strings.Join(filterKeys, ": ") + ":"
			return nil
		}
		if v == "" {
			continue
		}
		chips = addChip(chips, chip{k, v})
	}
	m.boardChips = chips
	if !m.threadOpen {
		m.boardSel, m.mainCur = "", 0
	}
	return nil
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
	if m.view.kind != entryBoard && len(m.msgChips) > 0 {
		m.msgChips = m.msgChips[:len(m.msgChips)-1]
		return m.loadItems(false)
	}
	if m.view.kind != entryBoard || len(m.boardChips) == 0 {
		return nil
	}
	m.boardChips = m.boardChips[:len(m.boardChips)-1]
	return nil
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
	}
	return c.key + " " + c.val
}

// goLink follows o: from a task, its thread.
func (m *Model) goLink() tea.Cmd {
	t, ok := m.linkStep()
	if !ok {
		return nil
	}
	if t.Thread == 0 {
		m.flash = "no thread for " + t.Step + " yet"
		return nil
	}
	m.wantSel, m.wantOpen = t.Thread, true
	return m.openView(view{kind: entryChannel, path: t.Channel})
}

func (m *Model) linkStep() (BoardStep, bool) {
	if m.threadOpen && m.detail.loaded {
		return m.detail.task, true
	}
	if len(m.boardRows) > 0 {
		return m.boardRows[m.mainCur], true
	}
	return BoardStep{}, false
}
