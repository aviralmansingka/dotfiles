package holotable

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

type Unfurler interface {
	Unfurl(ctx context.Context, url string) (bus.Unfurl, error)
}

func WithUnfurler(u Unfurler) Option { return func(m *Model) { m.rich.unfurler = u } }

func WithGraphics(getenv func(string) string, outerTerm func() string) Option {
	return func(m *Model) { m.gfx = detectGraphics(getenv, outerTerm) }
}

type richState struct {
	unfurler  Unfurler
	gen       int
	cards     map[string]bus.Unfurl
	asked     map[string]bool
	hidden    map[int64]bool
	hideAsked map[int64]bool
	urls      map[int64]msgURLs
	thumbs    map[string]thumb
	thumbBad  map[string]bool
	thumbAsk  map[string]bool
	kittyWant map[uint32]kittyJob
	kittySent map[uint32]bool
	slots     chan struct{}
}

type thumb struct {
	img image.Image
	px  image.Point
}

type kittyJob struct {
	img        image.Image
	cols, rows int
}

type preview struct {
	file bus.Attachment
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
		px  image.Point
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
				cmds = append(cmds, m.loadThumb(f.SHA256, m.attachmentPath(f)))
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

func (m *Model) attachmentPath(f bus.Attachment) func() (string, error) {
	ctx := m.ctx
	if f.ID == 0 {
		b, ok := m.store.(bus.Blobs)
		return func() (string, error) {
			if !ok || b.BlobPath(f.SHA256) == "" {
				return "", fmt.Errorf("%w: image %s", bus.ErrNotFound, f.Name)
			}
			return b.BlobPath(f.SHA256), nil
		}
	}
	s, ok := m.store.(AttachmentStore)
	return func() (string, error) {
		if !ok {
			return "", errors.New("this store keeps no attachment bytes")
		}
		_, stored, err := s.Attachment(ctx, strconv.FormatInt(f.ID, 10))
		return stored, err
	}
}

func (m *Model) loadThumb(sha string, path func() (string, error)) tea.Cmd {
	return func() tea.Msg {
		stored, err := path()
		if err != nil {
			return thumbMsg{sha: sha}
		}
		img, px, _ := decodeFile(stored)
		return thumbMsg{sha: sha, img: img, px: px}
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
		if f, ok := imageCardFile(v.card); ok && !m.rich.thumbAsk[f.SHA256] {
			m.rich.thumbAsk = setTrue(m.rich.thumbAsk, f.SHA256)
			return m.loadThumb(f.SHA256, m.attachmentPath(f)), true
		}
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
				m.rich.thumbs = map[string]thumb{}
			}
			m.rich.thumbs[v.sha] = thumb{v.img, v.px}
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
		if c, ok := m.rich.cards[u]; ok && c.Kind != bus.UnfurlNone && c.Kind != bus.UnfurlImage && c.Kind != "" {
			out = append(out, c)
		}
	}
	return out
}

func (m *Model) hasLinkPreviews(msg bus.Message) bool {
	if m.rich.hidden[msg.ID] {
		return false
	}
	for _, u := range m.msgURLs(msg) {
		if c := m.rich.cards[u]; c.Kind != "" && c.Kind != bus.UnfurlNone {
			return true
		}
	}
	return false
}

func (m *Model) hidePreviews() bool {
	msg, ok := m.selectedMsg()
	if !ok || !m.hasLinkPreviews(msg) {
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

func imageCardFile(c bus.Unfurl) (bus.Attachment, bool) {
	sha := c.Field("sha256")
	if c.Kind != bus.UnfurlImage || sha == "" {
		return bus.Attachment{}, false
	}
	size, _ := strconv.ParseInt(c.Field("size"), 10, 64)
	return bus.Attachment{Name: c.Title, Size: size, SHA256: sha, ContentType: c.Field("type")}, true
}

func (m *Model) previewsOf(msg bus.Message) []preview {
	var out []preview
	for _, f := range msg.Attachments {
		if _, ok := m.rich.thumbs[f.SHA256]; ok && isImage(f.Name, f.ContentType) {
			out = append(out, preview{f})
		}
	}
	if m.rich.hidden[msg.ID] {
		return out
	}
	for _, u := range m.msgURLs(msg) {
		if f, ok := imageCardFile(m.rich.cards[u]); ok {
			if _, ok := m.rich.thumbs[f.SHA256]; ok {
				out = append(out, preview{f})
			}
		}
	}
	return out
}

func (m *Model) chipFiles(msg bus.Message) []bus.Attachment {
	var out []bus.Attachment
	for _, f := range msg.Attachments {
		if _, shown := m.rich.thumbs[f.SHA256]; !shown || !isImage(f.Name, f.ContentType) {
			out = append(out, f)
		}
	}
	return out
}

func tileLayout(n, w int) (per, tileW int) {
	per = min(n, 4)
	for per > 1 && (w-2*(per-1))/per < 16 {
		per--
	}
	if per <= 1 {
		return 1, w
	}
	return per, (w - 2*(per-1)) / per
}

func (m *Model) imageRows(msg bus.Message, w int) []string {
	ps := m.previewsOf(msg)
	if len(ps) == 0 {
		return nil
	}
	per, tileW := tileLayout(len(ps), w)
	most := inlineRows
	if per > 1 {
		most = gridRows
	}
	var out []string
	for i := 0; i < len(ps); i += per {
		var tiles [][]string
		h := 0
		for _, p := range ps[i:min(len(ps), i+per)] {
			t := m.tile(p, tileW, most, m.thumbShown(msg.ID))
			tiles, h = append(tiles, t), max(h, len(t))
		}
		for r := range h {
			parts := make([]string, len(tiles))
			for j, t := range tiles {
				if r < len(t) {
					parts[j] = t[r]
				}
				parts[j] = fit(parts[j], tileW)
			}
			out = append(out, strings.Join(parts, "  "))
		}
	}
	return out
}

func (m *Model) tile(p preview, w, most int, shown bool) []string {
	rows := []string{m.pal.fg(m.pal.muted).Render(clip(p.file.Name+" · "+sizeText(p.file.Size), w))}
	if !shown || !m.gfx.truecolor {
		return rows
	}
	t := m.rich.thumbs[p.file.SHA256]
	cols, h := inlineCells(t.px, w, most)
	return append(rows, m.picture(p.file.SHA256, t.img, cols, h)...)
}

func (m *Model) picture(key string, img image.Image, cols, rows int) []string {
	if cols < 1 || rows < 1 {
		return nil
	}
	if m.gfx.proto != protoKitty {
		return halfBlocks(img, cols, rows, m.backdrop())
	}
	id := kittyID(key, cols, rows)
	if !m.rich.kittySent[id] {
		if m.rich.kittyWant == nil {
			m.rich.kittyWant = map[uint32]kittyJob{}
		}
		m.rich.kittyWant[id] = kittyJob{img, cols, rows}
	}
	return placeholderRows(id, cols, rows)
}

func (m *Model) kittyFlush() tea.Cmd {
	if len(m.rich.kittyWant) == 0 {
		return nil
	}
	var b strings.Builder
	for id, job := range m.rich.kittyWant {
		b.WriteString(kittyTransmit(id, job.img, job.cols, job.rows, m.gfx.tmux))
		m.rich.kittySent = setTrue(m.rich.kittySent, id)
	}
	m.rich.kittyWant = nil
	return tea.Raw(b.String())
}

func (m *Model) KittyCleanup() string {
	var b strings.Builder
	for id := range m.rich.kittySent {
		b.WriteString(kittyDeleteImage(id, m.gfx.tmux))
	}
	return b.String()
}

func (m *Model) previewAt(lines []string, start, line, col int, msg bus.Message, paneW int) int {
	isPic := func(i int) bool {
		s := ansi.Strip(lines[i])
		return strings.ContainsRune(s, '▀') || strings.ContainsRune(s, kittyPlaceholder)
	}
	ps := m.previewsOf(msg)
	cx := col - gutter(paneW)
	if len(ps) == 0 || line < start || line >= len(lines) || cx < 0 || !isPic(line) {
		return -1
	}
	per, tileW := tileLayout(len(ps), max(1, paneW-gutter(paneW)-1))
	k := cx / (tileW + 2)
	if k >= per {
		return -1
	}
	runs := 0
	for i := start; i <= line; i++ {
		if isPic(i) && (i == start || !isPic(i-1)) {
			runs++
		}
	}
	if idx := (runs-1)*per + k; idx < len(ps) {
		return idx
	}
	return -1
}

func mainPaneW(m *Model) int {
	_, w, _ := m.columns()
	return w
}

func threadPaneW(m *Model) int {
	_, _, w := m.columns()
	return max(0, w-m.threadEdge())
}

func (m *Model) fileHit(lines []string, start, line, col int, msg bus.Message, paneW int) tea.Cmd {
	if i := chipAt(lines, start, line, col); i >= 0 {
		if files := m.chipFiles(msg); i < len(files) {
			return m.viewFile(files[i])
		}
	}
	if i := m.previewAt(lines, start, line, col, msg, paneW); i >= 0 {
		return m.viewFile(m.previewsOf(msg)[i].file)
	}
	return nil
}
