package holotable

import (
	"cmp"
	"context"
	"image"
	"image/color"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

type Unfurler interface {
	Unfurl(ctx context.Context, url string) (bus.Unfurl, error)
}

func WithUnfurler(u Unfurler) Option { return func(m *Model) { m.rich.unfurler = u } }

func WithGraphics(getenv func(string) string) Option {
	return func(m *Model) { m.gfx = detectGraphics(getenv) }
}

const thumbRows = 6

type richState struct {
	unfurler  Unfurler
	gen       int
	cards     map[string]bus.Unfurl
	asked     map[string]bool
	hidden    map[int64]bool
	hideAsked map[int64]bool
	urls      map[int64]msgURLs
	thumbs    map[string]image.Image
	thumbBad  map[string]bool
	thumbAsk  map[string]bool
	slots     chan struct{}
}

type msgURLs struct {
	rev  int64
	urls []string
}

type (
	unfurledMsg struct {
		url  string
		card bus.Unfurl
	}
	hiddenMsg struct {
		ids    []int64
		hidden map[int64]bool
		err    error
	}
	thumbMsg struct {
		sha string
		img image.Image
	}
	hidePreviewMsg struct {
		id  int64
		err error
	}
)

func (m *Model) msgURLs(msg bus.Message) []string {
	if m.rich.unfurler == nil || msg.DeletedAt != nil || hiddenEvent(msg) {
		return nil
	}
	if e, ok := m.rich.urls[msg.ID]; ok && e.rev == msg.Revision {
		return e.urls
	}
	if m.rich.urls == nil {
		m.rich.urls = map[int64]msgURLs{}
	}
	urls := bus.URLs(msg.Text)
	m.rich.urls[msg.ID] = msgURLs{msg.Revision, urls}
	return urls
}

func (m *Model) richLoads() tea.Cmd {
	var cmds []tea.Cmd
	var ids []int64
	visit := func(msg bus.Message) {
		urls := m.msgURLs(msg)
		if len(urls) > 0 && !m.rich.hideAsked[msg.ID] {
			ids = append(ids, msg.ID)
		}
		for _, u := range urls {
			if !m.rich.asked[u] {
				m.rich.asked = setTrue(m.rich.asked, u)
				cmds = append(cmds, m.fetchUnfurl(u))
			}
		}
		for _, f := range msg.Attachments {
			if isImage(f.Name, f.ContentType) && !m.rich.thumbAsk[f.SHA256] {
				m.rich.thumbAsk = setTrue(m.rich.thumbAsk, f.SHA256)
				cmds = append(cmds, m.loadThumb(f))
			}
		}
	}
	for _, it := range m.items {
		visit(it.msg)
	}
	for _, msg := range m.thread {
		visit(msg)
	}
	if len(ids) > 0 {
		cmds = append(cmds, m.loadHidden(ids))
	}
	return tea.Batch(cmds...)
}

func setTrue[K comparable](s map[K]bool, k K) map[K]bool {
	if s == nil {
		s = map[K]bool{}
	}
	s[k] = true
	return s
}

const unfurlsInFlight = 4

func (m *Model) fetchUnfurl(url string) tea.Cmd {
	if m.rich.slots == nil {
		m.rich.slots = make(chan struct{}, unfurlsInFlight)
	}
	ctx, u, slots := m.ctx, m.rich.unfurler, m.rich.slots
	return func() tea.Msg {
		slots <- struct{}{}
		card, err := u.Unfurl(ctx, url)
		<-slots
		if err != nil && card.Kind == "" {
			card = bus.Unfurl{URL: url, Kind: bus.UnfurlNone}
		}
		return unfurledMsg{url: url, card: card}
	}
}

func (m *Model) loadHidden(ids []int64) tea.Cmd {
	for _, id := range ids {
		m.rich.hideAsked = setTrue(m.rich.hideAsked, id)
	}
	h, ok := m.store.(bus.UnfurlHider)
	if !ok {
		return nil
	}
	ctx := m.ctx
	return func() tea.Msg {
		hidden, err := h.HiddenUnfurls(ctx, ids)
		return hiddenMsg{ids: ids, hidden: hidden, err: err}
	}
}

func (m *Model) loadThumb(f bus.Attachment) tea.Cmd {
	s, ok := m.store.(AttachmentStore)
	if !ok {
		return nil
	}
	ctx := m.ctx
	return func() tea.Msg {
		_, stored, err := s.Attachment(ctx, strconv.FormatInt(f.ID, 10))
		if err != nil {
			return thumbMsg{sha: f.SHA256}
		}
		img, _ := decodeFile(stored)
		return thumbMsg{sha: f.SHA256, img: img}
	}
}

func (m *Model) updateRich(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case unfurledMsg:
		if m.rich.cards == nil {
			m.rich.cards = map[string]bus.Unfurl{}
		}
		m.rich.cards[v.url] = v.card
		m.rich.gen++
	case hiddenMsg:
		if v.err != nil {
			return nil, true
		}
		for id := range v.hidden {
			m.rich.hidden = setTrue(m.rich.hidden, id)
		}
		m.rich.gen++
	case thumbMsg:
		if v.img == nil {
			m.rich.thumbBad = setTrue(m.rich.thumbBad, v.sha)
		} else {
			if m.rich.thumbs == nil {
				m.rich.thumbs = map[string]image.Image{}
			}
			m.rich.thumbs[v.sha] = v.img
		}
		m.rich.gen++
	case hidePreviewMsg:
		if v.err != nil {
			m.flash = "✗ " + v.err.Error()
		}
	case viewerLoadedMsg:
		return m.viewerLoaded(v), true
	default:
		return nil, false
	}
	return nil, true
}

func (m *Model) cardsOf(msg bus.Message) []bus.Unfurl {
	if m.rich.hidden[msg.ID] {
		return nil
	}
	var out []bus.Unfurl
	for _, u := range m.msgURLs(msg) {
		if c, ok := m.rich.cards[u]; ok && c.Kind != bus.UnfurlNone && c.Kind != "" {
			out = append(out, c)
		}
	}
	return out
}

func (m *Model) hidePreviews() bool {
	msg, ok := m.selectedMsg()
	if !ok || len(m.cardsOf(msg)) == 0 {
		return false
	}
	m.rich.hidden = setTrue(m.rich.hidden, msg.ID)
	m.rich.gen++
	m.flash = "preview removed"
	return true
}

func (m *Model) hidePreviewCmd(id int64) tea.Cmd {
	h, ok := m.store.(bus.UnfurlHider)
	if !ok {
		return nil
	}
	ctx, actor := m.ctx, m.actor
	return func() tea.Msg { return hidePreviewMsg{id: id, err: h.HideUnfurls(ctx, actor, id)} }
}

func (m *Model) removePreview() tea.Cmd {
	if !m.hidePreviews() {
		return nil
	}
	return m.hidePreviewCmd(m.selectedID())
}

func (m *Model) cardColor(state string) color.Color {
	switch strings.ToLower(state) {
	case "open", "in progress", "started", "todo":
		return m.pal.accent
	case "merged", "done", "completed":
		return m.pal.roleJudge
	case "closed", "not planned", "canceled", "cancelled":
		return m.pal.alert
	}
	return m.pal.muted
}

func (m *Model) cardRows(c bus.Unfurl, w int) []string {
	bar := m.pal.fg(m.pal.line)
	if c.State != "" {
		bar = m.pal.fg(m.cardColor(c.State))
	}
	inner := max(1, w-2)
	mu, dot := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.muted).Render(" · ")
	var rows []string
	if c.Site != "" {
		rows = append(rows, mu.Render(clip(c.Site, inner)))
	}
	title := cmp.Or(c.Title, c.URL)
	if c.Kind == bus.UnfurlSlack {
		title = ""
		if c.Author != "" {
			rows = append(rows, m.inkStyle(inkBold).Render(clip(shortName(c.Author), inner)))
		}
	}
	if title != "" {
		rows = append(rows, m.pal.fg(m.pal.link).Bold(true).Render(clip(title, inner)))
	}
	var facts []string
	if c.State != "" {
		facts = append(facts, m.pal.fg(m.cardColor(c.State)).Render("● "+c.State))
	}
	if c.Author != "" && c.Kind != bus.UnfurlSlack {
		facts = append(facts, m.pal.fg(m.pal.text).Render(c.Author))
	}
	for _, f := range c.Fields {
		switch f.Key {
		case "ci":
			glyph, col := "◐", m.pal.stateClaimed
			switch f.Value {
			case "passing":
				glyph, col = "✓", m.pal.accent
			case "failing":
				glyph, col = "✗", m.pal.alert
			}
			facts = append(facts, m.pal.fg(col).Render(glyph+" CI "+f.Value))
		case "review":
			col := m.pal.accent
			if f.Value != "approved" {
				col = m.pal.warn
			}
			facts = append(facts, m.pal.fg(col).Render(f.Value))
		case "assignee":
			facts = append(facts, m.pal.fg(m.pal.text).Render(f.Value))
		case "priority":
			facts = append(facts, m.pal.fg(m.pal.text).Render(f.Value+" priority"))
		}
	}
	desc := c.Description
	if c.Kind == bus.UnfurlGitHub {
		desc = ""
	}
	if c.Kind == bus.UnfurlSlack {
		desc = strings.TrimSpace(c.Title + " " + c.Description)
	}
	if desc != "" {
		lines := wrapWords(desc, inner)
		if len(lines) > 2 {
			lines = append(lines[:1], clip(lines[1]+" …", inner))
		}
		for _, l := range lines {
			rows = append(rows, m.pal.fg(m.pal.text).Render(l))
		}
	}
	if len(facts) > 0 {
		rows = append(rows, clipStyled(strings.Join(facts, dot), inner))
	}
	for i, r := range rows {
		rows[i] = bar.Render("┃") + " " + r
	}
	return rows
}

func clipStyled(s string, w int) string {
	if lg.Width(s) <= w {
		return s
	}
	return fit(s, w)
}

func (m *Model) unfurlRows(msg bus.Message, w int) []string {
	var out []string
	for i, c := range m.cardsOf(msg) {
		if i > 0 {
			out = append(out, "")
		}
		out = append(out, m.cardRows(c, w)...)
	}
	return out
}

func (m *Model) thumbShown(id int64) bool {
	pin, ok := m.pinned[id]
	return !ok || pin
}

func (m *Model) thumbRows(msg bus.Message, w int) []string {
	var out []string
	mu := m.pal.fg(m.pal.muted)
	for _, f := range msg.Attachments {
		img, ok := m.rich.thumbs[f.SHA256]
		if !ok || !isImage(f.Name, f.ContentType) {
			continue
		}
		if !m.thumbShown(msg.ID) || m.motion.off || !m.gfx.truecolor {
			out = append(out, mu.Render(clip("▣ "+f.Name+" · gv to view", w)))
			continue
		}
		out = append(out, halfBlocks(img, min(w, thumbRows*6), thumbRows, m.backdrop())...)
	}
	return out
}
