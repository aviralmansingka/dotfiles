package holotable

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const (
	commsSection = "#comms"
	commsChatW   = 88
	missionPage  = 200
)

type commsState struct {
	mission            string
	questions, answers []bus.Message
	asks               []decisionItem
	spots, pinSpots    map[int]commsSpot
	loaded             int64
	read               map[string]int64
	sending            map[int64]bool
}

type commsSpot struct {
	handle string
	ask    int64
	pick   int
}

type commsAsksMsg struct {
	questions, answers []bus.Message
	err                error
}

type commsProject struct {
	name, chat string
	waiting    int
	unread     int64
}

func isComms(v view) bool {
	return v.kind == entryChannel && v.path != bus.CommanderChannel && bus.IsCommanderChat(v.path)
}

func (m *Model) onComms() bool { return m.opened && isComms(m.view) }

func (m *Model) commsMission() string {
	if m.onComms() && m.threadOpen {
		return m.comms.mission
	}
	return ""
}

func (m *Model) chatOf(handle, repo string) string {
	return bus.CommanderChat(mission.ProjectName(m.book.Projects, repo, m.book.Labels["m/"+handle]))
}

func (m *Model) commsProjects() []commsProject {
	var out []commsProject
	add := func(name string) {
		chat := bus.CommanderChat(name)
		if name == "" || slices.ContainsFunc(out, func(p commsProject) bool { return p.chat == chat }) {
			return
		}
		ch, _ := m.channel(chat)
		out = append(out, commsProject{name: name, chat: chat, unread: ch.Unread})
	}
	for _, p := range m.book.Projects {
		add(p.Name)
	}
	for _, repo := range m.book.Repos {
		add(mission.ProjectName(m.book.Projects, repo, nil))
	}
	for _, c := range m.msn.cards {
		add(mission.ProjectName(m.book.Projects, c.Repo, m.book.Labels["m/"+c.Handle]))
	}
	for _, ch := range m.channels {
		if v := (view{entryChannel, ch.Path}); isComms(v) && ch.ArchivedAt == nil {
			p, _ := bus.ChatProject(m.book.Projects, ch.Path)
			add(p.Name)
		}
	}
	for i := range out {
		for _, c := range m.projectCards(out[i].chat) {
			out[i].waiting += m.waitingOn(c)
		}
	}
	return out
}

func (m *Model) commsName(chat string) string {
	for _, p := range m.commsProjects() {
		if p.chat == chat {
			return p.name
		}
	}
	p, _ := bus.ChatProject(m.book.Projects, chat)
	return p.Name
}

func (m *Model) projectCards(chat string) []MissionCard {
	var out []MissionCard
	for _, c := range m.msn.cards {
		if m.chatOf(c.Handle, c.Repo) == chat {
			out = append(out, c)
		}
	}
	return out
}

func (m *Model) missionCardOf(handle string) (MissionCard, bool) {
	i := slices.IndexFunc(m.msn.cards, func(c MissionCard) bool { return c.Handle == handle })
	if i < 0 {
		return MissionCard{Handle: handle, Title: shortHandle(handle)}, false
	}
	c := m.msn.cards[i]
	if m.waitingOn(c) > 0 {
		c.Lane = LaneCall
	}
	return c, true
}

func (m *Model) asksOf(handle string) []decisionItem {
	var out []decisionItem
	for _, d := range m.comms.asks {
		if d.pending() && d.handle == handle && !m.comms.sending[d.q.ID] && slices.Contains(d.q.Mentions, m.actor) {
			out = append(out, d)
		}
	}
	return out
}

func pendingGate(c MissionCard) (MissionGate, bool) {
	i := slices.IndexFunc(c.Gates, func(g MissionGate) bool { return g.Status == "pending" })
	if i < 0 {
		return MissionGate{}, false
	}
	return c.Gates[i], true
}

func (m *Model) waitingOn(c MissionCard) int {
	n := len(m.asksOf(c.Handle))
	if _, ok := pendingGate(c); ok {
		n++
	}
	return n
}

func (m *Model) loadAsks() tea.Cmd {
	last := func(msgs []bus.Message) int64 {
		if len(msgs) == 0 {
			return 0
		}
		return msgs[len(msgs)-1].ID
	}
	ctx, s, q, a := m.ctx, m.store, last(m.comms.questions), last(m.comms.answers)
	return func() tea.Msg {
		questions, err := readAll(ctx, s, map[string]string{"kind": "decision"}, q)
		if err != nil {
			return commsAsksMsg{err: err}
		}
		answers, err := readAll(ctx, s, map[string]string{"kind": "answer"}, a)
		return commsAsksMsg{questions: questions, answers: answers, err: err}
	}
}

func joinMessages(have, more []bus.Message) []bus.Message {
	for _, msg := range more {
		if len(have) == 0 || msg.ID > have[len(have)-1].ID {
			have = append(have, msg)
		}
	}
	return have
}

func (m *Model) applyAsks(v commsAsksMsg) tea.Cmd {
	if v.err != nil {
		m.errs[srcMissions] = v.err
		return nil
	}
	c := &m.comms
	c.questions, c.answers = joinMessages(c.questions, v.questions), joinMessages(c.answers, v.answers)
	c.asks = pairDecisions(c.questions, c.answers)
	return m.rebuildSide()
}

func (m *Model) handlesIn(msg bus.Message) []string {
	type ref struct {
		at     int
		handle string
	}
	var refs []ref
	target := shortName(msg.Labels["delegation.target"])
	for _, c := range m.msn.cards {
		_, slug, _ := strings.Cut(c.Handle, "/")
		_, crew, _ := strings.Cut(target, "-")
		switch {
		case msg.Labels["mission.handle"] == c.Handle || msg.Labels["start.mission"] == c.Handle:
			refs = append(refs, ref{-1, c.Handle})
		case crew != "" && (crew == slug || strings.HasPrefix(target, "trooper-"+slug+"-")) && m.chatOf(c.Handle, c.Repo) == msg.Channel:
			refs = append(refs, ref{-1, c.Handle})
		default:
			if at := namedAt(msg.Text, c.Handle); at >= 0 {
				refs = append(refs, ref{at, c.Handle})
			}
		}
	}
	slices.SortStableFunc(refs, func(a, b ref) int { return cmp.Compare(a.at, b.at) })
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.handle
	}
	return out
}

func namedAt(text, handle string) int {
	part := func(b byte) bool {
		return b == '-' || b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	for from := 0; ; {
		i := strings.Index(text[from:], handle)
		if i < 0 {
			return -1
		}
		i += from
		end := i + len(handle)
		if (i == 0 || !part(text[i-1])) && (end == len(text) || !part(text[end])) {
			return i
		}
		from = end
	}
}

func isAsk(msg bus.Message) bool {
	return msg.Labels["kind"] == "decision" && msg.Labels["mission.handle"] != "" && msg.DeletedAt == nil
}

func (m *Model) withCards(items []item) []item {
	var out []item
	for _, it := range items {
		if it.stub {
			continue
		}
		it.card = ""
		if isAsk(it.msg) {
			it.card = it.msg.Labels["mission.handle"]
			out = append(out, it)
			continue
		}
		out = append(out, it)
		if !bus.IsAgent(it.msg.Author) || it.msg.DeletedAt != nil {
			continue
		}
		for _, h := range m.handlesIn(it.msg) {
			out = append(out, item{msg: it.msg, card: h, stub: true})
		}
	}
	return out
}

func (m *Model) recard() {
	if !m.onComms() || len(m.items) == 0 {
		return
	}
	at := m.items[m.mainCur]
	last := m.mainCur == len(m.items)-1
	m.items = m.withCards(m.items)
	m.mainCur = m.rowFor(at)
	if last {
		m.mainCur = len(m.items) - 1
	}
}

func (m *Model) rowFor(at item) int {
	row := 0
	for i, it := range m.items {
		if it.msg.ID == at.msg.ID && (it.card == at.card || !it.stub) {
			row = i
		}
		if it.msg.ID == at.msg.ID && it.card == at.card && it.stub == at.stub {
			return i
		}
	}
	return row
}

func (m *Model) openComms() tea.Cmd {
	ps := m.commsProjects()
	if len(ps) == 0 {
		m.flash = "no projects yet: register a repo or make a project"
		return nil
	}
	chat := ps[0].chat
	for _, p := range ps {
		if p.chat == m.last {
			chat = p.chat
		}
	}
	return m.goView(view{kind: entryChannel, path: chat})
}

func (m *Model) openCommsMission(handle string) tea.Cmd {
	c, _ := m.missionCardOf(handle)
	var cmd tea.Cmd
	if v := (view{kind: entryChannel, path: m.chatOf(handle, c.Repo)}); !m.onComms() || c.Repo != "" && m.view != v {
		cmd = m.openView(v)
	}
	m.threadOpen, m.focus, m.comms.mission = true, PaneThread, handle
	m.sideCur = m.rowOf(entryCommsMission, handle)
	return tea.Batch(cmd, m.loadThread())
}

func (m *Model) loadCommsThread() (tea.Cmd, bool) {
	if !m.onComms() {
		return nil, false
	}
	if !m.threadOpen {
		m.comms.mission = ""
		return nil, false
	}
	if m.comms.mission == "" {
		return nil, false
	}
	id := bus.ConversationID("m/" + m.comms.mission)
	if m.threadID == id {
		return nil, true
	}
	m.thread, m.threadCur, m.threadID, m.arrivedThread = nil, 0, id, map[int64]bool{}
	return m.readThread(false), true
}

func (m *Model) markMissionRead() tea.Cmd {
	h := m.commsMission()
	if h == "" || len(m.thread) == 0 || !m.threadAtBottom() || !m.engaged {
		return nil
	}
	path, id := "m/"+h, m.thread[len(m.thread)-1].ID
	if ch, ok := m.channel(path); !ok || ch.Unread == 0 || m.comms.read[path] >= id {
		return nil
	}
	if m.comms.read == nil {
		m.comms.read = map[string]int64{}
	}
	m.comms.read[path] = id
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		return markedMsg{path: path, id: id, err: s.SetReadPosition(ctx, actor, path, id)}
	}
}

func (m *Model) askByID(id int64) (decisionItem, bool) {
	i := slices.IndexFunc(m.comms.asks, func(d decisionItem) bool { return d.q.ID == id })
	if i < 0 {
		return decisionItem{}, false
	}
	return m.comms.asks[i], true
}

func (m *Model) tapSpot(s commsSpot) tea.Cmd {
	switch {
	case s.ask < 0:
		return m.answerFor(s.handle)
	case s.ask == 0:
		c, _ := m.missionCardOf(s.handle)
		g, ok := pendingGate(c)
		if !ok {
			return nil
		}
		if s.pick == 1 {
			return m.choose("Approve "+g.ID+"?", m.gateItems(s.handle, g.ID)[:2]...)
		}
		return m.startDecide(s.handle, g.ID, false)
	}
	d, ok := m.askByID(s.ask)
	if !ok || !d.pending() {
		return nil
	}
	if d.multi || s.pick == 0 {
		return m.openAsk(d.q.ID)
	}
	pick := s.pick
	return m.choose(bus.DecisionQuestion(d.q),
		sheetItem{"y", "Answer " + strconv.Itoa(pick) + ". " + d.opts[pick-1].Label, func() tea.Cmd { return m.answerAsk(d, pick) }},
		sheetItem{"n", "Add a note…", func() tea.Cmd { return m.noteAsk(d, pick) }},
		sheetItem{"q", "See the whole question", func() tea.Cmd { return m.openAsk(d.q.ID) }})
}

func (m *Model) gateItems(handle, id string) []sheetItem {
	return []sheetItem{
		{"y", "Approve " + id, func() tea.Cmd {
			if !m.mayDecide(id, true) {
				return nil
			}
			return m.decide(deciding{handle: handle, checkpoint: id, accept: true}, "Approved in Comms")
		}},
		{"n", "Approve with a note…", func() tea.Cmd { return m.startDecide(handle, id, true) }},
		{"r", "Ask for changes…", func() tea.Cmd { return m.startDecide(handle, id, false) }},
	}
}

func (m *Model) openAsk(id int64) tea.Cmd {
	cmd := m.openDecisions()
	m.decisions.want = id
	return cmd
}

func (m *Model) noteAsk(d decisionItem, pick int) tea.Cmd {
	return m.askMission("note · ", "say more, then enter sends "+strconv.Itoa(pick), false, func(note string) tea.Cmd {
		return m.postAnswer(d, decisionAnswer{picks: []int{pick}, note: note}, newIdem())
	})
}

func (m *Model) answerAsk(d decisionItem, pick int) tea.Cmd {
	return m.postAnswer(d, decisionAnswer{picks: []int{pick}}, newIdem())
}

func (m *Model) commsTarget() string {
	if m.focus == PaneThread {
		return m.commsMission()
	}
	if m.mainCur < len(m.items) {
		return m.items[m.mainCur].card
	}
	return ""
}

func (m *Model) answerFor(handle string) tea.Cmd {
	c, _ := m.missionCardOf(handle)
	if asks := m.asksOf(handle); len(asks) > 0 {
		return m.openAsk(asks[0].q.ID)
	}
	if g, ok := pendingGate(c); ok {
		return m.choose(c.Title+" · "+g.ID, m.gateItems(handle, g.ID)...)
	}
	m.flash = c.Title + " waits for nothing from you"
	return nil
}

func (m *Model) answerComms() tea.Cmd {
	if h := m.commsTarget(); h != "" {
		if m.focus == PaneMain && !m.items[m.mainCur].stub {
			return m.openAsk(m.items[m.mainCur].msg.ID)
		}
		return m.answerFor(h)
	}
	for _, c := range m.projectCards(m.view.path) {
		if m.waitingOn(c) > 0 {
			return m.answerFor(c.Handle)
		}
	}
	m.flash = "nothing here waits on you"
	return nil
}

func (m *Model) commsMenu(s screenID) (string, []sheetItem) {
	h := m.commsTarget()
	c, ok := m.missionCardOf(h)
	if h == "" || !ok {
		title, items := m.messageMenu()
		if s == screenComms {
			items = append([]sheetItem{m.notesItem()}, items...)
		}
		return cmp.Or(title, screenNames[s]), items
	}
	var items []sheetItem
	if s == screenComms {
		items = append(items, sheetItem{"t", "Open it beside the chat", func() tea.Cmd { return m.openCommsMission(h) }})
	}
	if m.waitingOn(c) > 0 {
		items = append(items, sheetItem{"a", "Answer…", m.answerComms})
	}
	items = append(items, sheetItem{"c", "Open its channel", func() tea.Cmd { return m.openChat(c) }},
		sheetItem{"m", "Open it in Missions", func() tea.Cmd { cmd := m.goView(view{kind: entryMissions}); m.openCard(c); return cmd }})
	for _, mv := range m.missionMoves(c) {
		if mission.Allow(actingProfile(m.actor), mv.needs) == nil {
			items = append(items, sheetItem{mv.key, strings.ToUpper(mv.hint[:1]) + mv.hint[1:] + "…", func() tea.Cmd { return m.makeMove(c, mv) }})
		}
	}
	if title, own := m.messageMenu(); s == screenCommsMission && len(own) > 0 {
		items = append(items, sheetItem{"l", "The selected message…", func() tea.Cmd { return m.choose(title, own...) }})
	}
	if s == screenComms {
		items = append(items, m.notesItem())
	}
	return c.Title, items
}

func (m *Model) commsOrder() []sectionChannel {
	var out []sectionChannel
	for _, p := range m.commsProjects() {
		out = append(out, sectionChannel{Path: p.chat, Name: p.name, Unread: p.unread})
	}
	return out
}

const (
	revealMost = 2 * time.Second
	revealTail = 14
)

type reveal struct{ pos, step, end float64 }

func (m *Model) startReveal(msg bus.Message) {
	if m.motion.off || !bus.IsAgent(msg.Author) || msg.Author == m.actor || msg.DeletedAt != nil {
		return
	}
	if m.motion.reveals == nil {
		m.motion.reveals = map[int64]*reveal{}
	}
	n := float64(len([]rune(msg.Text)) + revealTail)
	frames := revealMost.Seconds() * frameRate
	step := math.Max(2, n/frames)
	m.motion.reveals[msg.ID] = &reveal{step: step, end: step * frames * 1.5}
}

func (mo *motion) stepReveals() {
	for id, r := range mo.reveals {
		if r.pos += r.step; r.pos > r.end {
			delete(mo.reveals, id)
		}
	}
}

func (m *Model) revealed(id int64, lines []string, grouped bool) []string {
	r := m.motion.reveals[id]
	if r == nil {
		return lines
	}
	left := int(r.pos)
	var out []string
	for i, l := range lines {
		if i == 0 && !grouped {
			out = append(out, l)
			continue
		}
		plain := strings.TrimRight(ansi.Strip(l), " ")
		lead := lg.Width(plain) - lg.Width(strings.TrimLeft(plain, " "))
		n := lg.Width(plain) - lead
		if left >= n+revealTail {
			out = append(out, l)
		} else {
			sure, shown := lead+max(0, min(left-revealTail, n)), lead+min(left, n)
			out = append(out, fit(cut(l, 0, sure)+m.pal.fg(m.pal.faint).Render(ansi.Cut(plain, sure, shown)), lg.Width(l)))
		}
		if left -= n; left <= 0 {
			return out
		}
	}
	if left >= revealTail {
		delete(m.motion.reveals, id)
	}
	return out
}

func (m *Model) dockCols() (w, pad int) {
	if m.onComms() {
		cw, pad := commsCols(m.mainLaid())
		return cw + 2, pad - 1
	}
	return m.mainLaid(), 0
}

func (m *Model) tapCard(h hit) tea.Cmd {
	it := m.items[h.row]
	m.focus, m.mainCur = PaneMain, h.row
	if s, ok := m.comms.spots[h.line]; ok {
		return m.tapSpot(s)
	}
	m.navFrom, m.navigating = m.here(), true
	return m.openCommsMission(it.card)
}
