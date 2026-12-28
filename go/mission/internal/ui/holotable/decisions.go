package holotable

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

type decisionItem struct {
	q        bus.Message
	handle   string
	step     string
	question string
	opts     []bus.DecisionOption
	multi    bool
	answer   *bus.Message
	done     bool
}

func (d decisionItem) pending() bool { return !d.done }

func (d decisionItem) root() int64 { return cmp.Or(d.q.Re, d.q.ID) }

type decisionTab int

const (
	tabQuestion decisionTab = iota
	tabContext
	tabHistory
)

type decisionFloat struct {
	items        []decisionItem
	loaded       bool
	err          error
	want         int64
	wantHandle   string
	cur          int
	opt          int
	tab          decisionTab
	showAnswered bool
	typing       bool
	prompt       textarea.Model
	promptFor    int64
	context      map[int64][]bus.Message
	sending      bool
	idem         string
	note         string
}

type decisionsMsg struct {
	items []decisionItem
	err   error
}

type decisionContextMsg struct {
	id   int64
	msgs []bus.Message
}

type decisionSentMsg struct {
	id  int64
	err error
}

func (m *Model) openDecisions() tea.Cmd {
	want := int64(0)
	if msg, ok := m.selectedMsg(); ok && msg.Labels["kind"] == "decision" {
		want = msg.ID
	} else if root := m.threadRoot(); m.threadOpen && root != 0 {
		for _, msg := range m.thread {
			if msg.Labels["kind"] == "decision" && !m.decided(msg) {
				want = msg.ID
				break
			}
		}
	}
	p := newComposer("2 · 1 2 · your own words · # note")
	p.SetStyles(m.reply.Styles())
	p.SetHeight(1)
	m.decisions = &decisionFloat{want: want, prompt: p, context: map[int64][]bus.Message{}, idem: newIdem()}
	return m.loadDecisions()
}

func (m *Model) openMissionDecisions(handle string) tea.Cmd {
	cmd := m.openDecisions()
	m.decisions.wantHandle = handle
	return cmd
}

func (m *Model) loadDecisions() tea.Cmd {
	if m.decisions == nil {
		return nil
	}
	ctx, s := m.ctx, m.store
	return func() tea.Msg {
		items, err := fetchDecisions(ctx, s)
		return decisionsMsg{items: items, err: err}
	}
}

func readAll(ctx context.Context, s bus.Store, labels map[string]string, after int64) ([]bus.Message, error) {
	var all []bus.Message
	for {
		batch, err := s.Read(ctx, bus.ReadFilter{Labels: labels, After: after, Limit: 1000})
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < 1000 {
			return all, nil
		}
		after = batch[len(batch)-1].ID
	}
}

func fetchDecisions(ctx context.Context, s bus.Store) ([]decisionItem, error) {
	qs, err := readAll(ctx, s, map[string]string{"kind": "decision"}, 0)
	if err != nil {
		return nil, err
	}
	as, err := readAll(ctx, s, map[string]string{"kind": "answer"}, 0)
	if err != nil {
		return nil, err
	}
	return pairDecisions(qs, as), nil
}

func pairDecisions(qs, as []bus.Message) []decisionItem {
	var items []decisionItem
	for _, q := range qs {
		if q.DeletedAt != nil {
			continue
		}
		d := decisionItem{q: q, handle: cmp.Or(q.Labels["mission.handle"], q.Channel), step: q.Labels["step"], question: bus.DecisionQuestion(q)}
		d.opts, d.multi = bus.DecisionOptions(q)
		for i := range as {
			a := as[i]
			if a.ID > q.ID && a.DeletedAt == nil && (a.ReplyTo == q.ID || a.Labels["mission.question"] == strconv.FormatInt(q.ID, 10) ||
				a.Labels["mission.question"] == "" && a.Labels["mission.decision"] != "" && a.Labels["mission.decision"] == q.Labels["mission.decision"]) {
				d.answer, d.done = &a, true
				break
			}
		}
		if q.Labels["mission.legacy.delivered_at"] != "" {
			d.done = true
		}
		items = append(items, d)
	}
	first := map[string]int64{}
	for _, d := range items {
		if _, ok := first[d.handle]; !ok {
			first[d.handle] = 1 << 62
		}
		if d.pending() {
			first[d.handle] = min(first[d.handle], d.q.ID)
		}
	}
	slices.SortStableFunc(items, func(a, b decisionItem) int {
		return cmp.Or(cmp.Compare(first[a.handle], first[b.handle]), strings.Compare(a.handle, b.handle), cmp.Compare(a.q.ID, b.q.ID))
	})
	return items
}

func (m *Model) applyDecisions(v decisionsMsg) tea.Cmd {
	f := m.decisions
	if f == nil {
		return nil
	}
	var keep int64
	if vis := f.visible(); f.cur < len(vis) {
		keep = vis[f.cur].q.ID
	}
	f.items, f.err, f.loaded = v.items, v.err, true
	if f.want != 0 {
		keep, f.want = f.want, 0
		for _, d := range f.items {
			if d.q.ID == keep && !d.pending() {
				f.showAnswered = true
			}
		}
	}
	if handle := f.wantHandle; handle != "" {
		f.wantHandle = ""
		i := slices.IndexFunc(f.items, func(d decisionItem) bool { return d.handle == handle && d.pending() })
		if i < 0 {
			m.decisions, m.flash = nil, "nothing in "+handle+" waits on you"
			return nil
		}
		keep = f.items[i].q.ID
	}
	vis := f.visible()
	f.cur = 0
	for i, d := range vis {
		if d.q.ID == keep {
			f.cur = i
		}
	}
	if keep == 0 || len(vis) > 0 && vis[f.cur].q.ID != keep {
		for i, d := range vis {
			if d.pending() {
				f.cur = i
				break
			}
		}
	}
	return m.selectDecision()
}

func (f *decisionFloat) visible() []decisionItem {
	var out []decisionItem
	for _, d := range f.items {
		if d.pending() || f.showAnswered {
			out = append(out, d)
		}
	}
	return out
}

func (f *decisionFloat) current() (decisionItem, bool) {
	vis := f.visible()
	if f.cur < 0 || f.cur >= len(vis) {
		return decisionItem{}, false
	}
	return vis[f.cur], true
}

func (f *decisionFloat) waiting() int {
	n := 0
	for _, d := range f.items {
		if d.pending() {
			n++
		}
	}
	return n
}

func (m *Model) selectDecision() tea.Cmd {
	f := m.decisions
	d, ok := f.current()
	if !ok {
		return nil
	}
	if f.promptFor != d.q.ID {
		f.promptFor, f.opt, f.note = d.q.ID, 0, ""
		for i, o := range d.opts {
			if o.Recommended {
				f.opt = i
				break
			}
		}
		f.prompt.SetValue("")
		f.typing = d.pending() && len(d.opts) == 0 && !m.drawer()
		f.focusPrompt(f.typing)
		f.idem = newIdem()
	}
	if _, ok := f.context[d.q.ID]; ok {
		return nil
	}
	ctx, s, id, root := m.ctx, m.store, d.q.ID, d.root()
	return func() tea.Msg {
		msgs, err := s.Read(ctx, bus.ReadFilter{Thread: root, Before: id, Limit: 1000})
		if err != nil {
			return decisionContextMsg{id: id}
		}
		return decisionContextMsg{id: id, msgs: msgs[max(0, len(msgs)-3):]}
	}
}

func (f *decisionFloat) focusPrompt(on bool) {
	f.typing = on
	if on {
		f.prompt.Focus()
		f.prompt.CursorEnd()
	} else {
		f.prompt.Blur()
	}
}

type decisionAnswer struct {
	picks []int
	other string
	note  string
}

func parseDecisionAnswer(d decisionItem, text string) (decisionAnswer, error) {
	head, note, _ := strings.Cut(text, "#")
	a := decisionAnswer{note: strings.TrimSpace(note)}
	head = strings.TrimSpace(head)
	if head == "" {
		if len(d.opts) == 0 {
			return a, fmt.Errorf("write an answer")
		}
		return a, fmt.Errorf("pick an option: 1-%d", len(d.opts))
	}
	if len(d.opts) == 0 {
		a.other = head
		return a, nil
	}
	fields := strings.FieldsFunc(head, func(r rune) bool { return r == ' ' || r == ',' })
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil {
			a.picks, a.other = nil, strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(head, "other "), "o "))
			return a, nil
		}
		if n < 1 || n > len(d.opts) {
			return a, fmt.Errorf("%d is not an option: 1-%d", n, len(d.opts))
		}
		if !slices.Contains(a.picks, n) {
			a.picks = append(a.picks, n)
		}
	}
	if len(a.picks) > 1 && !d.multi {
		return a, fmt.Errorf("pick one option")
	}
	slices.Sort(a.picks)
	return a, nil
}

func (a decisionAnswer) text(d decisionItem) string {
	var lines []string
	for _, p := range a.picks {
		lines = append(lines, fmt.Sprintf("%d. %s", p, d.opts[p-1].Label))
	}
	if a.other != "" {
		if len(d.opts) > 0 {
			lines = append(lines, "Other: "+a.other)
		} else {
			lines = append(lines, a.other)
		}
	}
	out := strings.Join(lines, "\n")
	if a.note != "" {
		out += "\n\n" + a.note
	}
	return out
}

func (f *decisionFloat) setPicks(picks []int) {
	_, note, hasNote := strings.Cut(f.prompt.Value(), "#")
	v := strings.Trim(fmt.Sprint(picks), "[]")
	if hasNote {
		v += " #" + note
	}
	f.prompt.SetValue(v)
	f.prompt.CursorEnd()
}

func (f *decisionFloat) picked() []int {
	d, ok := f.current()
	if !ok {
		return nil
	}
	a, err := parseDecisionAnswer(d, f.prompt.Value())
	if err != nil {
		return nil
	}
	return a.picks
}

func (m *Model) sendDecision() tea.Cmd {
	f := m.decisions
	d, ok := f.current()
	if !ok || !d.pending() || f.sending {
		return nil
	}
	text := f.prompt.Value()
	if strings.TrimSpace(strings.SplitN(text, "#", 2)[0]) == "" && len(d.opts) > 0 && !d.multi && !f.typing {
		text = strconv.Itoa(f.opt+1) + text
	}
	a, err := parseDecisionAnswer(d, text)
	if err != nil {
		f.note = err.Error()
		return nil
	}
	f.sending, f.note = true, ""
	return m.postAnswer(d, a, f.idem)
}

func (m *Model) postAnswer(d decisionItem, a decisionAnswer, idem string) tea.Cmd {
	labels := map[string]string{"kind": "answer"}
	if len(a.picks) > 0 {
		labels[bus.LabelPick] = bus.FormatPicks(a.picks)
	}
	in := bus.PostInput{Author: m.actor, Channel: d.q.Channel, Re: d.root(), ReplyTo: d.q.ID, Text: a.text(d), Labels: labels, IdempotencyKey: idem, Reserved: true}
	if m.comms.sending == nil {
		m.comms.sending = map[int64]bool{}
	}
	m.comms.sending[d.q.ID] = true
	ctx, s, id := m.ctx, m.store, d.q.ID
	return func() tea.Msg {
		_, err := postResolved(ctx, s, in)
		return decisionSentMsg{id: id, err: err}
	}
}

func (m *Model) applyDecisionSent(v decisionSentMsg) tea.Cmd {
	if v.err != nil {
		delete(m.comms.sending, v.id)
	}
	f := m.decisions
	if f == nil {
		if m.flash = "answered"; v.err != nil {
			m.flash = v.err.Error()
			return nil
		}
		return tea.Batch(m.loadAsks(), m.loadItems(true), m.readThread(true))
	}
	f.sending = false
	if v.err != nil {
		f.note = v.err.Error()
		return nil
	}
	reload := tea.Batch(m.loadAsks(), m.loadItems(true), m.readThread(true))
	f.idem, f.typing, f.promptFor = newIdem(), false, 0
	f.prompt.SetValue("")
	for i := range f.items {
		if f.items[i].q.ID == v.id {
			f.items[i].done = true
			m.flash = "answered " + cmp.Or(f.items[i].step, "#"+strconv.FormatInt(v.id, 10)) + ": " + ansi.Truncate(f.items[i].question, 40, "…")
		}
	}
	if f.waiting() == 0 && !f.showAnswered {
		m.decisions = nil
		return reload
	}
	vis := f.visible()
	f.cur = min(f.cur, max(0, len(vis)-1))
	for i, d := range vis {
		if d.pending() {
			f.cur = i
			break
		}
	}
	return tea.Batch(m.selectDecision(), m.loadDecisions(), reload)
}

func (m *Model) decisionKey(msg tea.KeyPressMsg) tea.Cmd {
	f := m.decisions
	k := msg.String()
	if k == "ctrl+c" {
		return tea.Quit
	}
	d, have := f.current()
	if f.typing {
		switch k {
		case "enter":
			return m.sendDecision()
		case "esc":
			f.focusPrompt(false)
			return nil
		}
		var cmd tea.Cmd
		f.prompt, cmd = f.prompt.Update(msg)
		f.note = ""
		f.prompt.SetHeight(min(4, max(1, f.prompt.LineCount())))
		return cmd
	}
	f.note = ""
	n := 0
	if have && d.pending() {
		n = len(d.opts)
	}
	switch {
	case k == "esc":
		m.decisions = nil
	case k == "space":
		return m.choose("Decisions", m.decisionMenu(d, have)...)
	case k == "h" || k == "left":
		return m.moveDecision(-1)
	case k == "l" || k == "right":
		return m.moveDecision(1)
	case k == "j" || k == "down":
		f.opt = min(f.opt+1, max(0, n-1))
	case k == "k" || k == "up":
		f.opt = max(f.opt-1, 0)
	case !have || !d.pending():
	case len(k) == 1 && k[0] >= '1' && k[0] <= '9' && int(k[0]-'0') <= n:
		f.toggle(d, int(k[0]-'0'))
	case k == "enter":
		return m.sendDecision()
	case k == "i":
		f.focusPrompt(true)
	}
	return nil
}

func (m *Model) decisionMenu(d decisionItem, have bool) []sheetItem {
	f := m.decisions
	tab := func(t decisionTab) func() tea.Cmd { return run(func() { f.tab = t }) }
	answered := "Show answered"
	if f.showAnswered {
		answered = "Hide answered"
	}
	var items []sheetItem
	if have && d.pending() {
		items = append(items, sheetItem{"#", "Add a note…", run(func() { f.startNote(d) })})
	}
	if have {
		items = append(items, sheetItem{"o", "Open in its thread", func() tea.Cmd { return m.jumpToDecision(d, true) }},
			sheetItem{"q", "Question", tab(tabQuestion)}, sheetItem{"c", "Context", tab(tabContext)}, sheetItem{"H", "History", tab(tabHistory)})
	}
	return append(items, sheetItem{"A", answered, m.toggleAnswered})
}

func (f *decisionFloat) startNote(d decisionItem) {
	v := strings.TrimRight(f.prompt.Value(), " ")
	if !strings.Contains(v, "#") {
		if v == "" && !d.multi && len(d.opts) > 0 {
			v = strconv.Itoa(f.opt + 1)
		}
		f.prompt.SetValue(strings.TrimSpace(v + " # "))
		f.prompt.InsertString(" ")
	}
	f.focusPrompt(true)
}

func (m *Model) toggleAnswered() tea.Cmd {
	f := m.decisions
	d, _ := f.current()
	f.showAnswered = !f.showAnswered
	f.cur = max(0, slices.IndexFunc(f.visible(), func(x decisionItem) bool { return x.q.ID == d.q.ID }))
	return m.selectDecision()
}

func (f *decisionFloat) toggle(d decisionItem, n int) {
	f.opt = n - 1
	picks := f.picked()
	if !d.multi {
		f.setPicks([]int{n})
		return
	}
	if i := slices.Index(picks, n); i >= 0 {
		picks = slices.Delete(picks, i, i+1)
	} else {
		picks = append(picks, n)
		slices.Sort(picks)
	}
	if len(picks) == 0 {
		_, note, ok := strings.Cut(f.prompt.Value(), "#")
		f.prompt.SetValue("")
		if ok {
			f.prompt.SetValue("#" + note)
		}
		return
	}
	f.setPicks(picks)
}

func (m *Model) moveDecision(delta int) tea.Cmd {
	f := m.decisions
	if n := len(f.visible()); n > 0 {
		f.cur = (f.cur + delta + n) % n
	}
	return m.selectDecision()
}

func (m *Model) jumpToDecision(d decisionItem, ok bool) tea.Cmd {
	if !ok {
		return nil
	}
	m.decisions = nil
	return m.goToMessage(d.q)
}

func (m *Model) goToMessage(msg bus.Message) tea.Cmd {
	v, root := view{kind: entryChannel, path: msg.Channel}, threadRoot(msg)
	if m.opened && m.view == v {
		for i, it := range m.items {
			if it.msg.ID == root {
				m.mainCur, m.threadOpen, m.focus = i, true, PaneThread
				m.wantReply = msg.ID
				return m.loadThread()
			}
		}
	}
	m.msgChips = nil
	m.wantSel, m.wantOpen, m.wantReply = root, true, msg.ID
	m.threadOpen = false
	return m.goView(v)
}

func (m *Model) decided(msg bus.Message) bool {
	chain, id := msg.Labels["mission.decision"], strconv.FormatInt(msg.ID, 10)
	if msg.Labels["mission.legacy.delivered_at"] != "" {
		return true
	}
	answered := func(a bus.Message) bool {
		return a.ID > msg.ID && a.Labels["kind"] == "answer" && a.DeletedAt == nil &&
			(a.ReplyTo == msg.ID || a.Labels["mission.question"] == id || a.Labels["mission.question"] == "" && chain != "" && a.Labels["mission.decision"] == chain)
	}
	for _, a := range m.thread {
		if answered(a) {
			return true
		}
	}
	for _, it := range m.items {
		if answered(it.msg) {
			return true
		}
	}
	return false
}

func (m *Model) threadDecisionWaiting() bool {
	if !m.threadOpen {
		return false
	}
	for _, msg := range m.thread {
		if msg.Labels["kind"] == "decision" && msg.DeletedAt == nil && !m.decided(msg) {
			return true
		}
	}
	return false
}

func (m *Model) decisionBox() (string, bool) {
	f := m.decisions
	if m.drawer() {
		return m.decisionDrawer(), true
	}
	w := min(m.width-4, 128)
	h := min(m.height-2, 32)
	rw := min(40, w/3)
	dw := w - 4 - rw - 3
	inner := h - 4
	rail := m.decisionRail(rw)
	right := m.decisionRight(dw, inner)
	var body []string
	for i := 0; i < inner; i++ {
		a, b := "", ""
		if i < len(rail) {
			a = rail[i]
		}
		if i < len(right) {
			b = right[i]
		}
		body = append(body, fit(a, rw)+" "+m.pal.fg(m.pal.line).Render("│")+" "+fit(b, dw))
	}
	body = append(body, m.hintRows(math.MaxInt, false, " · ", m.decisionHints()...)...)
	title := fmt.Sprintf("Decisions · %d waiting", f.waiting())
	return m.box(w, h-1, title, strings.Join(body, "\n"), true), false
}

func (m *Model) decisionRail(w int) []string {
	f := m.decisions
	muted := m.pal.fg(m.pal.muted)
	if !f.loaded {
		return []string{muted.Render("loading…")}
	}
	if f.err != nil {
		return []string{m.pal.fg(m.pal.alert).Render(f.err.Error())}
	}
	vis := f.visible()
	var rows []string
	if len(vis) == 0 {
		rows = append(rows, muted.Render("Nothing waits on you."))
	}
	group := ""
	for i, d := range vis {
		if d.handle != group {
			if group != "" {
				rows = append(rows, "")
			}
			group = d.handle
			n := 0
			for _, x := range vis {
				if x.handle == group && x.pending() {
					n++
				}
			}
			head := m.pal.fg(m.pal.grey2).Render("▾ ") + m.pal.fg(m.pal.bright).Bold(true).Render(ansi.Truncate(group, w-8, "…"))
			if n > 0 {
				head += " " + m.tag(m.pal.decision, m.pal.pillText, true, strconv.Itoa(n))
			}
			rows = append(rows, head)
		}
		mark := m.pal.fg(m.pal.decision).Render("◆")
		at := hhmm(d.q.CreatedAt)
		if !d.pending() {
			mark = m.pal.fg(m.pal.accent).Render("✓")
			if d.answer != nil {
				at = hhmm(d.answer.CreatedAt)
			}
		}
		cur := "  "
		if i == f.cur {
			cur = m.pal.fg(m.pal.insert).Render("▸ ")
		}
		left := cur + mark + " "
		if d.step != "" {
			left += m.tag(m.pal.solid, m.pal.accent, false, d.step) + " "
		}
		row := left + fit(m.pal.fg(m.pal.text).Render(oneLine(d.question)), max(1, w-lg.Width(left)-6)) + " " + muted.Render(at)
		if i == f.cur {
			row = m.selected(row, w, false)
		}
		rows = append(rows, row)
	}
	if n := len(f.items) - f.waiting(); n > 0 && !f.showAnswered {
		rows = append(rows, "", m.pal.fg(m.pal.grey2).Render("▸ ")+muted.Render(fmt.Sprintf("answered · %d · ", n))+m.pal.fg(m.pal.insert).Render("space A")+muted.Render(" show"))
	} else if f.showAnswered {
		rows = append(rows, "", m.pal.fg(m.pal.grey2).Render("▾ ")+muted.Render("answered shown · ")+m.pal.fg(m.pal.insert).Render("space A")+muted.Render(" hide"))
	}
	return rows
}

func oneLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

func (m *Model) decisionTabNames() []string {
	f := m.decisions
	d, _ := f.current()
	return []string{"Question", fmt.Sprintf("Context %d", len(f.context[d.q.ID])), fmt.Sprintf("History %d", len(m.decisionHistory(d)))}
}

func (m *Model) decisionTabs() string {
	f := m.decisions
	var parts []string
	for i, n := range m.decisionTabNames() {
		if decisionTab(i) == f.tab {
			parts = append(parts, m.tag(m.pal.frameFocus, m.pal.pillText, true, " "+n+" "))
		} else {
			parts = append(parts, m.pal.fg(m.pal.muted).Render(" "+n+" "))
		}
	}
	return strings.Join(parts, " ")
}

func (m *Model) decisionRight(w, h int) []string {
	f := m.decisions
	d, ok := f.current()
	if !ok {
		return nil
	}
	rows := []string{m.decisionTabs(), ""}
	var body []string
	switch f.tab {
	case tabContext:
		body = m.decisionContext(d, w)
	case tabHistory:
		body = m.decisionHistoryRows(d, w)
	default:
		body = m.decisionQuestion(d, w)
	}
	var prompt []string
	if d.pending() {
		prompt = m.decisionPrompt(d, w)
	}
	room := h - len(rows) - len(prompt)
	if f.tab == tabHistory && len(body) > room {
		body = body[len(body)-room:]
	}
	if len(body) > room {
		body = body[:max(0, room)]
	}
	rows = append(rows, body...)
	for len(rows) < h-len(prompt) {
		rows = append(rows, "")
	}
	return append(rows, prompt...)
}

func (m *Model) decisionHead(d decisionItem) string {
	_, role, _, _ := RoleBadge(d.q.Author)
	muted := m.pal.fg(m.pal.muted)
	return m.badge(d.q.Author) + " " + m.pal.fg(m.roleColor(d.q.Author, role)).Bold(true).Render(d.q.Author) +
		muted.Render(" · "+hhmm(d.q.CreatedAt)) + muted.Render(" · ") + m.pal.fg(m.pal.link).Render(fmt.Sprintf("#%d", d.q.ID))
}

func (m *Model) wrapRows(s string, w int) []string {
	return strings.Split(lg.NewStyle().Width(max(1, w)).Render(s), "\n")
}

func (m *Model) decisionQuestion(d decisionItem, w int) []string {
	f := m.decisions
	muted, text := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text)
	rows := []string{m.decisionHead(d), ""}
	rows = append(rows, m.wrapRows(m.pal.fg(m.pal.bright).Bold(true).Render(d.question), w)...)
	rows = append(rows, "")
	picked := map[int]bool{}
	if d.pending() {
		for _, p := range f.picked() {
			picked[p] = true
		}
	} else if d.answer != nil {
		for _, p := range bus.Picks(d.answer.Labels) {
			picked[p] = true
		}
	}
	for i, o := range d.opts {
		mark := "( )"
		if d.multi {
			mark = "[ ]"
		}
		on := picked[i+1]
		markInk := muted
		if on {
			mark = map[bool]string{true: "[x]", false: "(•)"}[d.multi]
			markInk = m.pal.fg(m.pal.accent)
		}
		focus := d.pending() && i == f.opt
		cur := "  "
		if focus {
			cur = m.pal.fg(m.pal.insert).Render("▸ ")
		}
		ink := text
		if !d.pending() {
			ink = m.pal.fg(m.pal.faint)
			if on {
				ink = m.pal.fg(m.pal.bright).Bold(true)
			}
		}
		left := cur + markInk.Render(mark) + muted.Render(fmt.Sprintf(" %d  ", i+1))
		star := ""
		if o.Recommended {
			star = m.pal.fg(m.pal.decision).Render("★ recommended")
		}
		row := left + fit(ink.Render(o.Label), max(1, w-lg.Width(left)-lg.Width(star)-1)) + " " + star
		if focus {
			row = m.selected(row, w, !f.typing)
		}
		rows = append(rows, row)
		if focus && o.Detail != "" {
			rows = append(rows, "        "+muted.Render(ansi.Truncate(o.Detail, w-8, "…")))
		}
	}
	if d.pending() {
		if len(d.opts) > 0 {
			rows = append(rows, "      "+muted.Render("or write your own at the prompt"))
		}
		return rows
	}
	if d.answer == nil {
		return append(rows, muted.Render("answered outside the bus"))
	}
	body := d.answer.Text
	if len(d.opts) > 0 && len(bus.Picks(d.answer.Labels)) > 0 {
		_, body, _ = strings.Cut(body, "\n\n")
	}
	if body = strings.TrimSpace(body); body != "" {
		rows = append(rows, "")
		rows = append(rows, m.wrapRows(m.pal.fg(m.pal.accent).Render("┃ ")+text.Render(body), w)...)
	}
	rows = append(rows, "", m.badge(d.answer.Author)+" "+m.pal.fg(m.pal.bright).Bold(true).Render(d.answer.Author)+
		muted.Render(" answered at "+hhmm(d.answer.CreatedAt)+" · ")+m.pal.fg(m.pal.link).Render(fmt.Sprintf("#%d", d.answer.ID)))
	return rows
}

func (m *Model) decisionContext(d decisionItem, w int) []string {
	msgs, ok := m.decisions.context[d.q.ID]
	muted := m.pal.fg(m.pal.muted)
	if !ok {
		return []string{muted.Render("loading…")}
	}
	if len(msgs) == 0 {
		return []string{muted.Render("Nothing came before it in its thread.")}
	}
	rows := []string{muted.Render(fmt.Sprintf("the %d posts before it in %s", len(msgs), d.q.Channel)), ""}
	for _, msg := range msgs {
		_, role, _, _ := RoleBadge(msg.Author)
		rows = append(rows, m.badge(msg.Author)+" "+m.pal.fg(m.roleColor(msg.Author, role)).Bold(true).Render(msg.Author)+"  "+muted.Render(hhmm(msg.CreatedAt)))
		lines := m.wrapRows(m.pal.fg(m.pal.text).Render(strings.TrimSpace(msg.Text)), w-6)
		if len(lines) > 4 {
			lines = append(lines[:4], muted.Render("…"))
		}
		for _, l := range lines {
			rows = append(rows, "      "+l)
		}
		rows = append(rows, "")
	}
	return rows
}

func (m *Model) decisionHistory(d decisionItem) []decisionItem {
	var out []decisionItem
	for _, x := range m.decisions.items {
		if x.handle == d.handle && !x.pending() {
			out = append(out, x)
		}
	}
	return out
}

func (m *Model) decisionHistoryRows(d decisionItem, w int) []string {
	muted := m.pal.fg(m.pal.muted)
	hist := m.decisionHistory(d)
	if len(hist) == 0 {
		return []string{muted.Render("No answered decisions in " + d.handle + " yet.")}
	}
	var rows []string
	for _, x := range hist {
		block := m.historyBlock(x, w-1)
		for i, l := range block {
			if x.q.ID == d.q.ID {
				block[i] = m.pal.fg(m.pal.frameFocus).Render("▌") + l
			} else {
				block[i] = " " + l
			}
		}
		rows = append(rows, block...)
		rows = append(rows, "")
	}
	return rows
}

func (m *Model) historyBlock(d decisionItem, w int) []string {
	muted := m.pal.fg(m.pal.muted)
	head := muted.Render("─ " + strings.TrimSpace(d.step+" · "+d.q.Author+" · "+hhmm(d.q.CreatedAt)) + " ")
	rows := []string{head + m.pal.fg(m.pal.line).Render(strings.Repeat("─", max(0, w-lg.Width(head))))}
	rows = append(rows, m.pal.fg(m.pal.accent).Render("✓ ")+m.pal.fg(m.pal.bright).Bold(true).Render(ansi.Truncate(d.question, w-2, "…")))
	picks := map[int]bool{}
	if d.answer != nil {
		for _, p := range bus.Picks(d.answer.Labels) {
			picks[p] = true
		}
	}
	for i, o := range d.opts {
		num, ink := muted.Render(fmt.Sprintf("  %d  ", i+1)), m.pal.fg(m.pal.faint)
		if picks[i+1] {
			num, ink = m.pal.fg(m.pal.accent).Render(fmt.Sprintf("  %d  ", i+1)), m.pal.fg(m.pal.bright).Bold(true)
		}
		rows = append(rows, num+ink.Render(ansi.Truncate(o.Label, w-5, "…")))
	}
	if d.answer == nil {
		return append(rows, "  "+muted.Render("answered outside the bus"))
	}
	ans := bus.FormatPicks(bus.Picks(d.answer.Labels))
	body := d.answer.Text
	if ans != "" {
		_, body, _ = strings.Cut(body, "\n\n")
	} else {
		ans, body, _ = strings.Cut(body, "\n\n")
	}
	rows = append(rows, m.pal.fg(m.pal.accent).Render("❯ ")+m.pal.fg(m.pal.bright).Render(ansi.Truncate(strings.ReplaceAll(ans, ",", " "), w-2, "…")))
	for _, l := range strings.Split(strings.TrimSpace(body), "\n") {
		if l != "" {
			rows = append(rows, "  "+muted.Render(ansi.Truncate("# "+l, w-2, "…")))
		}
	}
	return append(rows, "  "+m.pal.fg(m.pal.faint).Render(d.answer.Author+" · "+hhmm(d.answer.CreatedAt)))
}

func (m *Model) decisionPrompt(d decisionItem, w int) []string {
	f := m.decisions
	f.prompt.SetWidth(max(1, w-2))
	var rows []string
	for i, l := range strings.Split(f.prompt.View(), "\n") {
		p := "  "
		if i == 0 {
			p = m.pal.fg(m.pal.insert).Render("❯ ")
		}
		rows = append(rows, paint(p+l, w, m.pal.solid))
	}
	muted := m.pal.fg(m.pal.muted)
	hint := ""
	switch {
	case f.sending:
		hint = muted.Render("sending…")
	case f.note != "":
		hint = m.pal.fg(m.pal.alert).Render(f.note)
	default:
		if a, err := parseDecisionAnswer(d, f.prompt.Value()); err == nil {
			var labels []string
			for _, p := range a.picks {
				labels = append(labels, d.opts[p-1].Label)
			}
			if len(labels) > 0 {
				hint = muted.Render(bus.FormatPicks(a.picks)+" = ") + m.pal.fg(m.pal.text).Render(strings.Join(labels, ", "))
			} else if a.other != "" && len(d.opts) > 0 {
				hint = muted.Render("your own answer, not an option")
			}
		} else if len(d.opts) == 0 {
			hint = muted.Render("prose · alt+enter new line · space # adds a note")
		} else if d.multi {
			hint = muted.Render(fmt.Sprintf("pick any of 1-%d · space # adds a note", len(d.opts)))
		} else {
			hint = muted.Render(fmt.Sprintf("enter sends %d · space # adds a note", f.opt+1))
		}
	}
	return append(rows, "  "+ansi.Truncate(hint, w-2, "…"))
}

func (m *Model) decisionHints() []string {
	f := m.decisions
	d, ok := f.current()
	options := ok && d.pending() && len(d.opts) > 0
	switch {
	case m.drawer() && f.typing:
		return []string{"enter", "send", "esc", "options"}
	case m.drawer():
		pairs := []string{"h", "back", "l", "next", "space", "more", "esc", "close"}
		if ok && d.pending() {
			pairs = append([]string{"i", "own words", "enter", "send"}, pairs...)
		}
		if options {
			pairs = append([]string{"1-9", "pick"}, pairs...)
		}
		return pairs
	case f.typing:
		return []string{"enter", "send", "alt+enter", "new line", "esc", "stop writing"}
	}
	pairs := []string{"h l", "decision", "space", "more", "esc", "close"}
	if options {
		pick := "pick"
		if d.multi {
			pick = "toggle"
		}
		pairs = append([]string{fmt.Sprintf("1-%d", len(d.opts)), pick, "i", "own words", "enter", "send"}, pairs...)
	}
	return pairs
}

func (m *Model) decisionDrawer() string {
	f := m.decisions
	w := m.width
	inner := w - 4
	hints := m.hintRows(inner, false, " · ", m.decisionHints()...)
	head := strings.Join(m.decisionStrip(), m.pal.fg(m.pal.faint).Render("│"))
	if lg.Width(head) > inner {
		head = ansi.Truncate(head, inner-2, "") + m.pal.fg(m.pal.insert).Render(" ›")
	}
	h := min(m.height-1, 26)
	body := []string{head, m.pal.fg(m.pal.line).Render(strings.Repeat("─", inner))}
	if !f.loaded {
		body = append(body, m.pal.fg(m.pal.muted).Render("loading…"))
	} else if len(f.visible()) == 0 {
		body = append(body, m.pal.fg(m.pal.muted).Render("Nothing waits on you."))
	} else {
		body = append(body, m.decisionRight(inner, h-4-len(hints))...)
	}
	body = append(body, hints...)
	return m.box(w, len(body)+2, fmt.Sprintf("◆ Decisions · %d waiting", f.waiting()), strings.Join(body, "\n"), true)
}

func (m *Model) decisionStrip() []string {
	f := m.decisions
	var strip []string
	for i, d := range f.visible() {
		mark := m.pal.fg(m.pal.decision).Render("◆ ")
		if !d.pending() {
			mark = m.pal.fg(m.pal.accent).Render("✓ ")
		}
		s := " " + mark + m.pal.fg(m.pal.text).Render(strings.TrimSpace(d.step+" "+ansi.Truncate(oneLine(d.question), 18, "…"))) + " "
		if i == f.cur {
			s = paint(s, lg.Width(s), m.pal.selBg)
		}
		strip = append(strip, s)
	}
	return strip
}

func (m *Model) overlayBottom(frame, box string) string {
	rows, boxRows := strings.Split(frame, "\n"), strings.Split(box, "\n")
	y := max(0, len(rows)-len(boxRows))
	for i, b := range boxRows {
		if r := y + i; r < len(rows) {
			rows[r] = fit(b, m.width)
		}
	}
	return strings.Join(rows, "\n")
}
