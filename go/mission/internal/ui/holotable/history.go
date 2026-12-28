package holotable

import tea "charm.land/bubbletea/v2"

// historyMost caps the g o history; the oldest place goes first.
const historyMost = 100

// place is one location in the g o history: the view, whether its right
// pane was open and on what, and the selection and scroll to restore.
type place struct {
	ok      bool // a view was open: the frame was past loading
	view    view
	thread  bool  // the thread pane or the task card was open
	root    int64 // the selected main-pane message: the thread's root
	reply   int64 // the selected thread message
	mission string
	stub    string
	card    string // the task on the card
	task    string // the selected task
	tab     int    // the tasks view's state tab
	focus   Pane
	engaged bool // opened, not a sidebar preview
	// mainAt and threadAt are the selected row's distance from the top of
	// the main pane and of the thread pane: the scroll to restore. cardOff
	// is the card's scroll.
	mainAt, threadAt, cardOff int
}

// here is the place on screen now.
func (m *Model) here() place {
	p := place{ok: m.opened, view: m.view, thread: m.threadOpen, focus: m.focus, engaged: m.engaged,
		tab: m.taskTab, task: m.taskSel, mainAt: m.mainSelAt, threadAt: m.threadSelAt}
	if m.view.kind == entryTasks {
		if m.threadOpen {
			p.card, p.cardOff = m.detail.id, m.detail.off
		}
		return p
	}
	if m.mainCur < len(m.items) {
		p.root = m.items[m.mainCur].msg.ID
		if m.items[m.mainCur].stub {
			p.stub = m.items[m.mainCur].card
		}
	}
	p.mission = m.commsMission()
	if m.threadOpen && m.threadCur < len(m.thread) {
		p.reply = m.thread[m.threadCur].ID
	}
	return p
}

// same reports whether two places are one location: the same view, with
// the same thread or card open, or none. Selection and scroll differ freely.
func (p place) same(q place) bool {
	if p.view != q.view || p.thread != q.thread {
		return false
	}
	if !p.thread {
		return true
	}
	if p.view.kind == entryTasks {
		return p.card == q.card
	}
	if p.mission != "" || q.mission != "" {
		return p.mission == q.mission
	}
	return p.root == q.root
}

func (m *Model) historyAct(act action) bool {
	switch act {
	case actDown, actUp, actTop, actBottom, actHalfDown, actHalfUp:
		return m.focus == PaneSidebar
	}
	return true
}

// remember pushes from, the place a key left, once the key settled
// somewhere else. Moving from one sidebar preview to another records
// nothing: neither place was opened. Startup records nothing either; the
// first view is a preview until the actor moves.
func (m *Model) remember(from place) {
	now := m.here()
	if !from.ok || from.same(now) || (!from.engaged && !now.engaged) {
		return
	}
	if n := len(m.history); n > 0 && m.history[n-1].same(from) {
		m.history[n-1] = from // a consecutive duplicate: keep the latest selection
		return
	}
	m.history = append(m.history, from)
	if len(m.history) > historyMost {
		m.history = append(m.history[:0], m.history[len(m.history)-historyMost:]...)
	}
}

// goBack is g o: it pops the last place and goes there, restoring its
// selection and scroll where they are still valid. There is no forward
// key: ctrl+i is tab. Going back opens the place (it marks what is seen)
// only if it was opened when it was left; a preview comes back a preview.
func (m *Model) goBack() tea.Cmd {
	n := len(m.history)
	if n == 0 {
		m.flash = "no earlier place to go back to"
		return nil
	}
	p := m.history[n-1]
	m.history = m.history[:n-1]
	m.mode, m.replying = ModeNormal, false
	m.composer.Blur()
	m.reply.Blur()
	m.filter.Blur()

	var cmd tea.Cmd
	sameView := m.opened && p.view == m.view
	if !sameView {
		m.threadOpen, m.thread, m.threadID = false, nil, 0
		m.setView(p.view)
		m.opened = true
		m.rebuildSide()
		m.sideCur = m.rowOf(p.view.kind, p.view.path)
	}
	m.focus, m.engaged = p.focus, p.engaged

	if p.view.kind == entryTasks {
		m.taskTab, m.taskSel = p.tab, p.task
		if !sameView {
			cmd = m.loadItems(false)
		}
		m.threadOpen = p.thread
		if p.thread {
			if m.detail.id != p.card {
				m.detail = taskDetail{id: p.card}
			}
			m.detail.off = p.cardOff
			cmd = tea.Batch(cmd, m.readDetail())
		}
		m.wantMainAt = &p.mainAt
		return cmd
	}
	if !sameView {
		// The rows load first; applyItems restores the place over them.
		m.backTo = &p
		return m.loadItems(false)
	}
	return m.restoreRows(p)
}

// restoreRows selects p's root among the loaded rows, scrolls the main
// pane back, and reopens p's thread with its reply selected. A root that
// is gone leaves the selection where it is.
func (m *Model) restoreRows(p place) tea.Cmd {
	for i, it := range m.items {
		if it.msg.ID == p.root && (!it.stub || it.card == p.stub) {
			m.mainCur = i
		}
	}
	m.wantMainAt = &p.mainAt
	m.comms.mission = p.mission
	m.threadOpen = p.thread && (len(m.items) > 0 || p.mission != "")
	if !m.threadOpen {
		m.thread, m.threadID = nil, 0
		return nil
	}
	m.wantReply, m.wantThreadAt = p.reply, &p.threadAt
	return m.loadThread()
}
