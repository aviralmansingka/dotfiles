package holotable

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

// jumpKind is what picking a jump target does.
type jumpKind int

const (
	jumpView    jumpKind = iota // a view or a channel: open it
	jumpThread                  // a thread: open its channel with the thread
	jumpActor                   // an actor: filter the view by that author
	jumpProfile                 // the g a picker: act as this actor
	jumpHit
	jumpMission
)

// jumpTarget is one row of the jump list.
type jumpTarget struct {
	kind  jumpKind
	label string // what the query matches and the list shows
	view  view
	root  int64
	actor string
	msg   *bus.Message
	card  *MissionCard
	terms string
}

// jumpList is the open / or g a list: every target, the ones the
// query keeps in rank order, and the selected one.
type jumpList struct {
	missions bool
	search   bool
	seq      int
	note     string
	profile  bool
	all      []jumpTarget
	shown    []jumpTarget
	sel      int
	typing   bool
}

// fuzzyScore ranks how well query matches s as a case-insensitive
// subsequence, or -1 when it does not. Each matched letter scores 1, more
// at the start of a word (after # / @ - _ . or a space) and more right
// after the previous match; the best placement of the letters counts, and a
// shorter s wins a tie. An empty query matches everything equally.
func fuzzyScore(query, s string) int {
	q, c := []rune(strings.ToLower(query)), []rune(strings.ToLower(s))
	if len(q) == 0 {
		return 0
	}
	const none = -1 << 30
	// best[j] is the best score of the query so far with its last letter on c[j].
	best := make([]int, len(c))
	for i, r := range q {
		next := make([]int, len(c))
		before := none // the best of the previous row left of j-1
		for j := range c {
			next[j] = none
			if j >= 2 && i > 0 {
				before = max(before, best[j-2])
			}
			if c[j] != r {
				continue
			}
			pts := 1
			if j == 0 || strings.ContainsRune(" #/@-_.", c[j-1]) {
				pts += 3
			}
			switch {
			case i == 0:
				next[j] = pts
			case j >= 1 && best[j-1] > none:
				next[j] = max(before, best[j-1]+4) + pts
			case before > none:
				next[j] = before + pts
			}
		}
		best = next
	}
	top := none
	for _, v := range best {
		top = max(top, v)
	}
	if top == none {
		return -1
	}
	return top*100 - len(c)
}

// rankJump keeps the targets query matches, best first; an empty query
// keeps them all in list order.
func rankJump(all []jumpTarget, query string) []jumpTarget {
	type ranked struct {
		t     jumpTarget
		score int
	}
	var out []ranked
	for _, t := range all {
		if sc := fuzzyScore(query, t.label); sc >= 0 {
			out = append(out, ranked{t, sc})
		}
	}
	if query != "" {
		slices.SortStableFunc(out, func(a, b ranked) int { return b.score - a.score })
	}
	ts := make([]jumpTarget, len(out))
	for i, r := range out {
		ts[i] = r.t
	}
	return ts
}

// jumpTargets lists what / jumps to: the views, the channels, recent
// threads (opened ones from the g o history, then followed ones), and
// the actors.
func (m *Model) jumpTargets() []jumpTarget {
	ts := []jumpTarget{
		{kind: jumpView, label: "Inbox", view: view{kind: entryInbox}},
		{kind: jumpView, label: "Tags", view: view{kind: entryThreads}},
		{kind: jumpView, label: "Tasks", view: view{kind: entryTasks}},
		{kind: jumpView, label: "Scheduled", view: view{kind: entryScheduled}},
		{kind: jumpView, label: "Clones", view: view{kind: entryClones}},
	}
	if m.msn.src != nil {
		ts = append(ts, jumpTarget{kind: jumpView, label: "Missions", view: view{kind: entryMissions}})
	}
	if m.tickets.src != nil {
		ts = append(ts, jumpTarget{kind: jumpView, label: "Tickets", view: view{kind: entryTickets}})
	}
	if m.projects != nil {
		ts = append(ts, jumpTarget{kind: jumpView, label: "Projects", view: view{kind: entryProjects}})
	}
	for _, ch := range m.channels {
		ts = append(ts, jumpTarget{kind: jumpView, label: "#" + ch.Path, view: view{kind: entryChannel, path: ch.Path}})
	}
	seen := map[int64]bool{}
	for i := len(m.history) - 1; i >= 0; i-- {
		p := m.history[i]
		if p.thread && p.view.kind == entryChannel && p.root != 0 && !seen[p.root] {
			seen[p.root] = true
			ts = append(ts, jumpTarget{kind: jumpThread, label: fmt.Sprintf("thread %d in #%s", p.root, p.view.path), view: p.view, root: p.root})
		}
	}
	for _, f := range m.watches {
		if f.Thread != 0 && !seen[f.Thread] {
			seen[f.Thread] = true
			ts = append(ts, jumpTarget{kind: jumpView, label: fmt.Sprintf("★ thread %d", f.Thread), view: view{kind: entryFollowThread, path: fmt.Sprint(f.Thread)}})
		}
	}
	for _, a := range m.actors {
		ts = append(ts, jumpTarget{kind: jumpActor, label: "@" + a.ID, actor: a.ID})
	}
	return ts
}

// profileTargets lists the actors g a can act as, the acting one aside.
func (m *Model) profileTargets() []jumpTarget {
	var ts []jumpTarget
	for _, a := range m.actors {
		if a.ID != m.actor {
			ts = append(ts, jumpTarget{kind: jumpProfile, label: a.ID, actor: a.ID})
		}
	}
	return ts
}

// typedProfile is the actor a typed profile name stands for: a full actor
// id as typed, else a profile of the acting user.
func (m *Model) typedProfile(name string) string {
	if strings.Contains(name, "/") {
		return name
	}
	return m.actingUser() + "/" + name
}

// startActAs opens the g a picker on
// the composer row. The actors load as it opens.
func (m *Model) startActAs() tea.Cmd {
	m.showMain()
	m.mode, m.jump = ModeJump, &jumpList{profile: true}
	m.filter.Reset()
	m.filter.Prompt = "as "
	m.filter.Placeholder = "an actor, or a new profile name"
	m.refreshJump()
	return tea.Batch(m.filter.Focus(), m.loadActors())
}

// refreshJump re-ranks the list for the query, keeping the selection on
// the same target when it is still listed.
func (m *Model) refreshJump() {
	j := m.jump
	if j == nil || j.search {
		return
	}
	var keep jumpTarget
	if j.sel < len(j.shown) {
		keep = j.shown[j.sel]
	}
	query := strings.TrimSpace(m.filter.Value())
	switch {
	case j.missions:
		j.all = m.missionTargets()
	default:
		j.all = m.profileTargets()
	}
	j.shown = rankJump(j.all, query)
	if j.missions {
		j.note = ""
		if len(j.shown) == 0 {
			j.note = "no missions match"
		}
	}
	if j.profile && query != "" && bus.ValidActor(m.typedProfile(query)) == nil {
		id := m.typedProfile(query)
		known := id == m.actor
		for _, t := range j.all {
			known = known || t.actor == id
		}
		if !known {
			j.shown = append(j.shown, jumpTarget{kind: jumpProfile, label: "new profile " + id, actor: id})
		}
	}
	j.sel = 0
	for i, t := range j.shown {
		if t == keep || j.missions && keep.card != nil && t.card.Handle == keep.card.Handle {
			j.sel = i
		}
	}
}

func (m *Model) closeJump() {
	m.mode, m.jump = ModeNormal, nil
	m.filter.Blur()
	m.filter.Prompt = "/ "
}

// jumpKey types into the jump list: up and down (or ctrl+p, ctrl+n, tab)
// move, enter picks, esc closes.
func (m *Model) jumpKey(msg tea.KeyPressMsg) tea.Cmd {
	j := m.jump
	j.typing = true
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		m.closeJump()
		return nil
	case "enter":
		if query := strings.TrimSpace(m.filter.Value()); j.search && m.isMsgFilter(query) {
			m.closeJump()
			return m.applyMsgFilter(query)
		}
		if len(j.shown) == 0 {
			return nil
		}
		return m.pickJump(j.shown[j.sel])
	case "up", "ctrl+p", "shift+tab":
		j.sel = max(0, j.sel-1)
		return nil
	case "down", "ctrl+n", "tab":
		j.sel = min(max(0, len(j.shown)-1), j.sel+1)
		return nil
	}
	var cmd tea.Cmd
	before := m.filter.Value()
	m.filter, cmd = m.filter.Update(msg)
	if j.missions && before != m.filter.Value() {
		j.shown = nil
	}
	if j.search {
		return tea.Batch(cmd, m.runSearch())
	}
	m.refreshJump()
	return cmd
}

// pickJump goes where a jump target leads.
func (m *Model) pickJump(t jumpTarget) tea.Cmd {
	m.closeJump()
	m.navFrom, m.navigating = m.here(), true
	switch t.kind {
	case jumpMission:
		m.openCard(*t.card)
		return nil
	case jumpHit:
		return m.pickHit(t)
	case jumpProfile:
		return m.switchProfile(t.actor)
	case jumpActor:
		if m.view.kind == entryTasks {
			return m.applyFilter("owner:" + t.actor)
		}
		return m.applyMsgFilter("by:" + t.actor)
	case jumpThread:
		if m.opened && m.view == t.view {
			for i, it := range m.items {
				if it.msg.ID == t.root {
					m.mainCur, m.threadOpen, m.focus = i, true, PaneThread
					return m.loadThread()
				}
			}
		}
		m.wantSel, m.wantOpen, m.threadOpen = t.root, true, false
	}
	return m.goView(t.view)
}

// jumpRows are the jump list's rows as drawn.
func (m *Model) jumpRows() []string {
	var rows []string
	if m.jump.note != "" {
		return []string{" " + m.pal.fg(m.pal.muted).Render(m.jump.note) + " "}
	}
	for _, t := range m.jump.shown {
		switch t.kind {
		case jumpMission:
			rows = append(rows, m.missionJumpRow(*t.card))
		case jumpHit:
			rows = append(rows, m.hitRow(t))
		case jumpActor, jumpProfile:
			rows = append(rows, " "+m.badge(t.actor)+" "+m.pal.fg(m.pal.text).Render(t.label)+" ")
		default:
			rows = append(rows, " "+m.pal.fg(m.pal.text).Render(t.label)+" ")
		}
	}
	return rows
}

// switchProfile makes actor the acting actor. Everything kept per actor is
// dropped and loads again as at startup: its saved state, so its last view
// opens, its sidebar with unread counts, its inbox and follows.
func (m *Model) switchProfile(actor string) tea.Cmd {
	if err := bus.ValidActor(actor); err != nil {
		m.flash = err.Error()
		return nil
	}
	if actor == m.actor {
		m.flash = "already acting as " + actor
		return nil
	}
	m.actor = actor
	m.opened, m.listed, m.stateLoaded, m.engaged = false, false, false, false
	m.view, m.side, m.sideCur, m.focus = view{}, nil, 0, PaneSidebar
	m.folded, m.last, m.lastView, m.history = map[string]bool{}, "", "", nil
	m.notifications, m.mentionPending = notificationSettings{}, false
	m.channels, m.watches, m.rootCounts = nil, nil, nil
	m.inbox, m.threadsUnread, m.threadInbox = 0, 0, map[int64]bool{}
	m.inboxUnread, m.inboxReason, m.msgChips = false, "", nil
	m.threadOpen, m.thread, m.threadID, m.items, m.mainCur = false, nil, 0, nil, 0
	m.wantSel, m.wantOpen, m.backTo = 0, false, nil
	m.flash = "acting as " + actor
	return tea.Batch(m.loadState(), m.loadSidebar(), m.loadNotes())
}

// selectedID is the message y yanks: the thread pane's selection when it
// has focus, else the main pane's.
func (m *Model) selectedID() int64 {
	switch {
	case m.view.kind == entryTasks, m.view.kind == entryScheduled, m.view.kind == entryNotes:
		return 0
	case m.focus == PaneThread && m.threadOpen && m.threadCur < len(m.thread):
		return m.thread[m.threadCur].ID
	case m.mainCur < len(m.items):
		return m.items[m.mainCur].msg.ID
	}
	return 0
}

// yank copies the selected message's id, or with cmd its mission read
// command, to the clipboard with OSC 52, which works over ssh and tmux.
func (m *Model) yank(cmd bool) tea.Cmd {
	id := m.selectedID()
	if id == 0 {
		m.flash = "select a message to yank"
		return nil
	}
	text := fmt.Sprint(id)
	if cmd {
		text = "mission read " + text
	}
	return m.clip(text)
}

func (m *Model) yankRaw() tea.Cmd {
	msg, ok := m.selectedMsg()
	if !ok {
		m.flash = "select a message to yank"
		return nil
	}
	m.flash = fmt.Sprintf("yanked the raw text of %d", msg.ID)
	return tea.Raw(ansi.SetSystemClipboard(msg.Text))
}

func (m *Model) clip(text string) tea.Cmd {
	m.flash = "yanked " + text
	return tea.Raw(ansi.SetSystemClipboard(text))
}

// msgFilterKeys are the tokens / takes outside tasks; reason is the inbox's.
func (m *Model) msgFilterKeys() []string {
	if m.view.kind == entryInbox {
		return []string{"by", "label", "text", "reason"}
	}
	return []string{"by", "label", "text"}
}

// applyMsgFilter turns a / line into chips on the message view. Words after
// text: up to the next token belong to it, so text:WORDS takes a phrase.
func (m *Model) applyMsgFilter(input string) tea.Cmd {
	keys := m.msgFilterKeys()
	var toks []chip
	for _, word := range strings.Fields(input) {
		k, v, ok := strings.Cut(word, ":")
		switch {
		case ok && slices.Contains(keys, k):
			toks = append(toks, chip{k, v})
		case len(toks) > 0 && toks[len(toks)-1].key == "text":
			toks[len(toks)-1].val += " " + word
		case !ok:
			return m.startSearch(input)
		default:
			m.flash = "filter by " + strings.Join(keys, ": ") + ":"
			return nil
		}
	}
	chips := m.msgChips
	for _, c := range toks {
		if c.key == "reason" && !slices.Contains(inboxReasons[1:], c.val) {
			m.flash = "reason is " + strings.Join(inboxReasons[1:], ", ")
			return nil
		}
		if c.val != "" {
			chips = addChip(chips, c)
		}
	}
	m.msgChips = chips
	return m.loadItems(false)
}

// clearMsgFilter is esc on a filtered message view.
func (m *Model) clearMsgFilter() tea.Cmd {
	if len(m.msgChips) == 0 {
		return nil
	}
	m.msgChips = nil
	return m.loadItems(false)
}

// msgReadFilter is the port read filter the chips make, and the inbox
// reason they ask for.
func msgReadFilter(chips []chip) (f bus.ReadFilter, reason string) {
	for _, c := range chips {
		switch c.key {
		case "by":
			f.Author = c.val
		case "text":
			f.Text = c.val
		case "reason":
			reason = c.val
		case "label":
			k, v, ok := strings.Cut(c.val, "=")
			if !ok {
				f.LabelKeys = append(f.LabelKeys, k)
				continue
			}
			if f.Labels == nil {
				f.Labels = map[string]string{}
			}
			f.Labels[k] = v
		}
	}
	return f, reason
}

// narrowItems keeps the rows the port's read filter f matches: an inbox
// entry whose message matches, else a thread root whose root or any reply
// matches. The read starts just before the oldest row, so it stays as
// small as the view.
func narrowItems(ctx context.Context, s bus.Store, v view, items []item, f bus.ReadFilter) ([]item, error) {
	if len(items) == 0 || f.Author == "" && f.Text == "" && len(f.Labels) == 0 && len(f.LabelKeys) == 0 {
		return items, nil
	}
	oldest := items[0].msg.ID
	for _, it := range items {
		oldest = min(oldest, it.msg.ID)
	}
	f.After = oldest - 1
	switch v.kind {
	case entryChannel:
		f.Channel = v.path
	case entryFollowThread:
		f.Thread = oldest
	}
	msgs, err := chatMessages(ctx, s, f)
	if err != nil {
		return nil, err
	}
	ids, roots := map[int64]bool{}, map[int64]bool{}
	for _, msg := range msgs {
		ids[msg.ID], roots[msg.ID] = true, true
		if msg.Re != 0 {
			roots[msg.Re] = true
		}
	}
	var out []item
	for _, it := range items {
		if v.kind == entryInbox && ids[it.msg.ID] || v.kind != entryInbox && roots[it.msg.ID] {
			out = append(out, it)
		}
	}
	return out, nil
}

// viewKey names a view for holotable.json; a followed thread is not kept.
func viewKey(v view) string {
	switch v.kind {
	case entryInbox:
		return "inbox"
	case entryThreads:
		return "tags"
	case entryTasks:
		return "tasks"
	case entryMissions:
		return "missions"
	case entryTickets:
		return "tickets"
	case entryChannel:
		return "channel"
	}
	return ""
}

// focusChannels is g c: focus moves to the sidebar's channels, the cursor
// on the open channel, else the channel last opened, else the first one, so
// j and k pick a channel from there. A channel the cursor lands on that is
// not open shows as a preview, as moving the cursor does; enter opens it.
func (m *Model) focusChannels() tea.Cmd {
	row := -1
	for i, r := range m.side {
		if r.kind != entryChannel || isComms(r.view()) && r.view() != m.view {
			continue
		}
		if row < 0 || r.path == m.last && m.view.kind != entryChannel || m.view.kind == entryChannel && r.path == m.view.path {
			row = i
		}
	}
	if row < 0 {
		m.flash = "no channels yet"
		return nil
	}
	m.focus, m.sideCur = PaneSidebar, row
	if r := m.side[row]; r.view() != m.view {
		if m.threadOpen && m.view.kind != entryTasks {
			m.threadOpen, m.thread, m.threadID = false, nil, 0
		}
		m.setView(r.view())
		return m.loadItems(false)
	}
	return nil
}
