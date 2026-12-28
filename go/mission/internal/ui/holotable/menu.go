package holotable

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func run(do func()) func() tea.Cmd { return func() tea.Cmd { do(); return nil } }

func (m *Model) openMenu() {
	title, items := m.menu()
	if len(items) == 0 {
		m.flash = "nothing to do here"
		return
	}
	m.actions = &actionSheet{title: title, items: items}
}

func (m *Model) menu() (string, []sheetItem) {
	s := m.screen()
	switch s {
	case screenSidebar, screenDrawer:
		return m.sidebarMenu()
	case screenScheduled:
		return m.scheduleMenu()
	case screenTasks, screenTaskCard:
		return m.taskMenu(s)
	case screenBoard, screenMission, screenEdits:
		return m.missionMenu(s)
	case screenClones, screenClonesDay:
		items := []sheetItem{{"w", "Today, 7 days or all", m.cycleClonesWindow}}
		if s == screenClonesDay && m.phone() {
			items = append(items, sheetItem{"+", "Zoom in", func() tea.Cmd { return m.do(actZoomIn) }}, sheetItem{"-", "Zoom out", func() tea.Cmd { return m.do(actZoomOut) }})
			if m.clones.window != 0 {
				items = append(items, sheetItem{"b", "Back to the days", m.back})
			}
		}
		if s == screenClonesDay {
			items = append(items, sheetItem{"0", "Fit the time axis", run(func() { m.clones.zoomSet = false })})
			if r, ok := m.laneRow(); ok && r.kind == rowLane {
				items = append(items, sheetItem{"o", "Open " + shortName(r.lane.actor), m.openLaneAgent})
			}
		}
		return screenNames[s], items
	case screenTickets, screenTicket:
		return m.ticketMenu()
	case screenProjects:
		return m.projectMenu()
	case screenNotes:
		return m.noteMenu()
	case screenComms, screenCommsMission:
		return m.commsMenu(s)
	}
	title, items := m.messageMenu()
	if _, d := m.fileDraft(); d != nil {
		items = append(items, sheetItem{"X", "Drop the last attached file", run(m.dropFile)})
	}
	if m.view.kind == entryInbox && m.focus == PaneMain {
		items = append(items, m.triageItems()...)
	}
	if title == "" {
		title = screenNames[s]
	}
	return title, items
}

func (m *Model) watchItem(label string, target bus.FollowTarget) sheetItem {
	verb := "Watch "
	if slices.Contains(m.watches, target) {
		verb = "Unwatch "
	}
	return sheetItem{"f", verb + label, m.toggleFollow}
}

func (m *Model) archivedItem() sheetItem {
	label := "Show archived"
	if m.showArchived {
		label = "Hide archived"
	}
	return sheetItem{".", label, m.toggleArchived}
}

func (m *Model) archiveItem() (sheetItem, bool) {
	paths, _ := m.archiveTargets()
	if len(paths) == 0 {
		return sheetItem{}, false
	}
	label := "Restore "
	if slices.ContainsFunc(paths, func(p string) bool { ch, _ := m.channel(p); return ch.ArchivedAt == nil }) {
		label = "Archive "
	}
	return sheetItem{"A", label + channelsNamed(paths), m.startArchive}, true
}

func (m *Model) sidebarMenu() (string, []sheetItem) {
	title, items := screenNames[screenSidebar], []sheetItem{}
	if m.sideCur < len(m.side) {
		switch r := m.side[m.sideCur]; r.kind {
		case entryChannel:
			title = "#" + channelName(r.path)
			if isComms(r.view()) {
				title = r.label
			}
			items = append(items, m.watchItem("channel", bus.FollowTarget{Channel: r.path}))
			if it, ok := m.archiveItem(); ok {
				items = append(items, it)
			}
		case entryFollowThread:
			title = "Thread " + r.path
			items = append(items, sheetItem{"f", "Unwatch thread", m.toggleFollow})
		}
	}
	return title, append(items, sheetItem{"n", "New channel…", m.askChannel}, m.archivedItem())
}

func (m *Model) askChannel() tea.Cmd {
	return m.askMission("new channel · ", "PATH, and --private to hide it", false, func(text string) tea.Cmd {
		cmd, err := m.newChannel("", strings.Fields(text))
		if err != nil {
			m.flash = err.Error()
		}
		return cmd
	})
}

func (m *Model) projectMenu() (string, []sheetItem) {
	var items []sheetItem
	if it, ok := m.archiveItem(); ok {
		items = append(items, it)
	}
	if m.projects != nil {
		items = append(items, sheetItem{"n", "New project…", m.startProjForm}, sheetItem{"I", "Import from Linear…", m.startProjImport})
	}
	return screenNames[screenProjects], append(items,
		sheetItem{"x", "Mark or unmark", run(m.toggleMark)},
		sheetItem{"F", "Mark finished missions", run(m.markFinished)},
		m.archivedItem())
}

func (m *Model) taskMenu(s screenID) (string, []sheetItem) {
	t, ok := m.linkTask()
	if !ok {
		return screenNames[s], nil
	}
	var items []sheetItem
	if s == screenTaskCard && m.detail.loaded {
		for _, mv := range m.offered(t) {
			items = append(items, sheetItem{mv.key, strings.ToUpper(mv.label[:1]) + mv.label[1:], func() tea.Cmd { return m.taskAction(mv.key) }})
		}
	}
	if t.Thread != 0 {
		items = append(items, sheetItem{"o", "Open thread", m.goLink})
	}
	return missionOf(t.ID) + " " + t.Step, items
}

func (m *Model) missionMenu(s screenID) (string, []sheetItem) {
	c, opened := m.openMission()
	if !opened {
		c, _, _ = m.selectedCard()
	}
	var items []sheetItem
	if s == screenMission || s == screenEdits {
		items = append(items, sheetItem{"a", "Answer…", m.answerMission})
	}
	if s == screenEdits {
		return c.Handle, append(items, sheetItem{"e", "Ask Cody for a change…", func() tea.Cmd { return m.askCody(c) }})
	}
	if s == screenMission {
		items = append(items, sheetItem{"m", "Change the model…", run(m.startPick)}, sheetItem{"e", "Spec edits", run(m.openEdits)}, sheetItem{"o", "Open the step's agent", m.startOpenStepAgent})
	}
	if s == screenBoard || s == screenMission {
		items = append(items, sheetItem{"c", "Open the chat", func() tea.Cmd { return m.openChat(c) }})
	}
	if c.Handle != "" {
		for _, mv := range m.missionMoves(c) {
			if mission.Allow(actingProfile(m.actor), mv.needs) == nil {
				items = append(items, sheetItem{mv.key, strings.ToUpper(mv.hint[:1]) + mv.hint[1:] + "…", func() tea.Cmd { return m.makeMove(c, mv) }})
			}
		}
		if !mission.MissionStatus(c.Status).Finished() {
			items = append(items, sheetItem{"D", "Edit the brief", func() tea.Cmd { return m.openBrief(c.Handle) }})
		}
	}
	if s == screenBoard {
		done, repos := "Show finished", "Show all repos"
		if m.msn.showDone {
			done = "Hide finished"
		}
		if m.msn.all {
			repos = "Show one repo"
		}
		items = append(items, sheetItem{"n", "New mission…", m.newMission}, sheetItem{"d", done, run(m.toggleDone)})
		if m.msn.repo != "" {
			items = append(items, sheetItem{"a", repos, run(m.toggleRepos)})
		}
	}
	return cmp.Or(c.Handle, screenNames[s]), items
}

func (m *Model) openGo() {
	place := func(key, label string, kind entryKind) sheetItem {
		return sheetItem{key, label, func() tea.Cmd { return m.goView(view{kind: kind}) }}
	}
	items := []sheetItem{place("i", "Inbox", entryInbox), {"C", "Comms", m.openComms}, {"c", "Channels", m.focusChannels}, place("@", "Tags", entryThreads), place("t", "Tasks", entryTasks)}
	if m.msn.src != nil {
		items = append(items, place("m", "Missions", entryMissions))
	}
	if m.tickets.src != nil {
		items = append(items, place("k", "Tickets", entryTickets))
	}
	items = append(items, place("l", "Clones", entryClones))
	if m.projects != nil {
		items = append(items, place("p", "Projects", entryProjects))
	}
	m.actions = &actionSheet{title: "Go to", items: append(items,
		place("s", "Scheduled", entryScheduled),
		sheetItem{"d", "Decisions", m.openDecisions},
		sheetItem{"g", "Top of this list", func() tea.Cmd { return m.do(actTop) }},
		sheetItem{"o", "Back to where you were", func() tea.Cmd { m.navigating = false; return m.goBack() }},
		sheetItem{"a", "Act as…", func() tea.Cmd { return m.startActAs() }})}
}

func (m *Model) choose(title string, items ...sheetItem) tea.Cmd {
	m.actions = &actionSheet{title: title, items: items}
	return nil
}

func (m *Model) checkpointItems(handle, id string) []sheetItem {
	return []sheetItem{
		{"y", "Approve " + id, func() tea.Cmd { return m.approve(handle, id) }},
		{"a", "Approve with a note…", func() tea.Cmd { return m.startDecide(handle, id, true) }},
		{"r", "Ask for changes…", func() tea.Cmd { return m.startDecide(handle, id, false) }},
	}
}

func (m *Model) answerMessage() tea.Cmd {
	msg, ok := m.selectedMsg()
	if handle, id, isCheckpoint := checkpointOf(msg); ok && isCheckpoint {
		return m.choose("Checkpoint "+id, m.checkpointItems(handle, id)...)
	}
	if m.focus == PaneThread && len(m.thread) > 0 && !m.threadDecisionWaiting() {
		if handle, id, isCheckpoint := checkpointOf(m.thread[0]); isCheckpoint {
			return m.choose("Checkpoint "+id, m.checkpointItems(handle, id)...)
		}
	}
	return m.openDecisions()
}

func (m *Model) answerMission() tea.Cmd {
	c, ok := m.openMission()
	if !ok {
		if c, _, _ = m.selectedCard(); c.Handle == "" {
			m.flash = "no mission selected"
			return nil
		}
	}
	if m.msn.edits {
		return m.answerSelectedEdit(c)
	}
	review := func() {
		m.openCard(c)
		m.openEdits()
	}
	var items []sheetItem
	for _, g := range c.Gates {
		if g.Status == "pending" {
			items = append(items, m.checkpointItems(c.Handle, g.ID)...)
			break
		}
	}
	edits := len(pendingEdits(c))
	if len(items) == 0 {
		if edits > 0 {
			review()
			return nil
		}
		return m.openMissionDecisions(c.Handle)
	}
	if edits > 0 {
		items = append(items, sheetItem{"e", "Review " + plural(edits, "spec edit", "spec edits"), run(review)})
	}
	return m.choose("Waiting on you", append(items, sheetItem{"d", "Its decisions", func() tea.Cmd { return m.openMissionDecisions(c.Handle) }})...)
}

func (m *Model) sheetKey(msg tea.KeyPressMsg) tea.Cmd {
	s := m.actions
	k := msg.String()
	switch k {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		m.actions = nil
		return nil
	case "enter":
		return m.pickSheet(s.sel)
	}
	if i := slices.IndexFunc(s.items, func(it sheetItem) bool { return it.key == k }); i >= 0 {
		return m.pickSheet(i)
	}
	switch k {
	case "j", "down", "tab":
		s.sel = (s.sel + 1) % len(s.items)
	case "k", "up", "shift+tab":
		s.sel = (s.sel + len(s.items) - 1) % len(s.items)
	}
	return nil
}

func (m *Model) pickSheet(i int) tea.Cmd {
	do := m.actions.items[i].act
	m.actions = nil
	m.navFrom, m.navigating = m.here(), true
	return do()
}

func (m *Model) messageMenu() (string, []sheetItem) {
	msg, ok := m.selectedMsg()
	if !ok {
		return "", nil
	}
	inMain := m.focus == PaneMain
	live := msg.DeletedAt == nil
	var items []sheetItem
	add := func(on bool, key, label string, act func() tea.Cmd) {
		if on {
			items = append(items, sheetItem{key, label, act})
		}
	}
	add(true, "r", "Reply", func() tea.Cmd { return m.startReply(false) })
	add(live, "+", "React", run(m.openReactions))
	add(inMain, "t", "Open thread", m.open)
	add(true, "R", "Quote reply", func() tea.Cmd { return m.startReply(true) })
	add(msg.Labels["kind"] == "decision" && live && !m.decided(msg), "a", "Answer…", m.openDecisions)
	if handle, id, isCheckpoint := checkpointOf(msg); isCheckpoint {
		add(true, "A", "Approve "+id+"…", func() tea.Cmd { return m.startDecide(handle, id, true) })
		add(true, "V", "Ask for changes…", func() tea.Cmd { return m.startDecide(handle, id, false) })
	}
	if t, isAgent := agentTarget(msg); isAgent && m.agents != nil {
		add(true, "o", "Open "+t.who(), m.startOpenAgent)
	}
	add(len(shellCommands(msg.Text)) > 0, "e", "Run commands…", m.startRun)
	add(len(msg.Attachments) > 0, "v", "View attachment", func() tea.Cmd { return m.fileKey(actViewFile) })
	add(len(msg.Attachments) > 0, "O", "Open attachment", func() tea.Cmd { return m.fileKey(actOpenFile) })
	add(msg.Author == m.actor && live, "E", "Edit", m.startEdit)
	add(msg.Author == m.actor && live, "D", "Delete", run(m.startDelete))
	add(live, "L", "Label…", m.startLabel)
	add(true, "y", "Copy…", func() tea.Cmd { return m.openCopy(msg) })
	expand := "Expand"
	if m.expanded(msg.ID, true) {
		expand = "Collapse"
	}
	add(m.longIDs[msg.ID] || len(m.previewsOf(msg)) > 0, "z", expand, run(m.togglePin))
	raw := "Show raw text"
	if m.raw[msg.ID] {
		raw = "Show rendered text"
	}
	add(true, "Z", raw, run(m.toggleRaw))
	add(m.hasLinkPreviews(msg), "x", "Remove preview", m.removePreview)
	items = append(items, m.watchItem("thread", bus.FollowTarget{Thread: threadRoot(msg)}))
	return fmt.Sprintf("Message %d", msg.ID), items
}

func (m *Model) openCopy(msg bus.Message) tea.Cmd {
	items := []sheetItem{
		{"y", "Message id", func() tea.Cmd { return m.yank(false) }},
		{"c", "Its mission read command", func() tea.Cmd { return m.yank(true) }},
		{"t", "Raw text", m.yankRaw},
	}
	if len(msg.Attachments) > 0 {
		items = append(items, sheetItem{"p", "Attachment path", func() tea.Cmd { return m.fileKey(actYankFile) }})
	}
	return m.choose("Copy", items...)
}
