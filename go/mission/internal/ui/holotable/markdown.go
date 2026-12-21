package holotable

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"mission.local/prototype/internal/ports/bus"
)

// collapseRows is how many body rows a long message shows until it is
// selected or pinned open; the rest is "▸ N more lines".
const collapseRows = 6

// ink is a span's inline style; the renderer maps it to a palette style.
// It is comparable, so equal neighbours merge into one styled run.
type ink uint8

const (
	inkBold ink = 1 << iota
	inkItalic
	inkCode
	inkLink
	inkMuted
)

// span is a run of text in one ink; a word is the spans between spaces.
type span struct {
	text string
	ink  ink
}

type word []span

func (wd word) String() string {
	var b strings.Builder
	for _, s := range wd {
		b.WriteString(s.text)
	}
	return b.String()
}

// split cuts wd after n bytes of its text.
func (wd word) split(n int) (head, rest word) {
	for i, s := range wd {
		if n >= len(s.text) {
			head, n = append(head, s), n-len(s.text)
			continue
		}
		if n > 0 {
			head = append(head, span{s.text[:n], s.ink})
		}
		rest = append(word{{s.text[n:], s.ink}}, wd[i+1:]...)
		break
	}
	return head, rest
}

// truncate cuts wd to w columns, the tail included, as ansi.Truncate does.
func (wd word) truncate(w int, tail string) word {
	plain := wd.String()
	if lg.Width(plain) <= w {
		return wd
	}
	head, _ := wd.split(len(ansi.Truncate(plain, max(0, w-lg.Width(tail)), "")))
	if tail != "" {
		k := ink(0)
		if len(head) > 0 {
			k = head[len(head)-1].ink
		} else if len(wd) > 0 {
			k = wd[0].ink
		}
		head = append(head, span{tail, k})
	}
	return head
}

// wrapSpans is wrapWords over styled words: one paragraph's words wrapped
// to w columns, a line being the words joined by single spaces. It always
// returns at least one line.
func wrapSpans(words []word, w int, more func(string) int) [][]word {
	if more == nil {
		more = func(string) int { return 0 }
	}
	width := func(wd word) int { s := wd.String(); return lg.Width(s) + more(s) }
	var out [][]word
	var line []word
	lineW := 0
	for _, wd := range words {
		if s := wd.String(); strings.HasPrefix(s, "@") && width(wd) > w && w > 1 {
			if len(line) > 0 {
				out = append(out, line)
			}
			out, line, lineW = append(out, []word{wd.truncate(max(1, w-more(s)), "…")}), nil, 0
			continue
		}
		for lg.Width(wd.String()) > w {
			if len(line) > 0 {
				out, line, lineW = append(out, line), nil, 0
			}
			n := len(ansi.Truncate(wd.String(), w, ""))
			if n == 0 { // a wide rune in a one-column pane
				_, n = utf8.DecodeRuneInString(wd.String())
			}
			head, rest := wd.split(n)
			out, wd = append(out, []word{head}), rest
		}
		switch ww := width(wd); {
		case len(line) == 0:
			line, lineW = []word{wd}, ww
		case lineW+1+ww <= w:
			line, lineW = append(line, wd), lineW+1+ww
		default:
			out, line, lineW = append(out, line), []word{wd}, ww
		}
	}
	return append(out, line)
}

func joinWords(line []word) string {
	s := make([]string, len(line))
	for i, wd := range line {
		s[i] = wd.String()
	}
	return strings.Join(s, " ")
}

var mdParser = goldmark.New().Parser()

// body renders msg's text as markdown in w columns: one styled line per
// row, none wider than w. open draws data blocks in full. card is whether
// any of it is a card, which bounds itself. Should the renderer ever fail,
// the text is drawn plain, so no message is lost to its markup.
func (m *Model) body(msg bus.Message, w int, open bool) (lines []string, card bool) {
	msg = m.crewText(msg)
	defer func() {
		if recover() != nil {
			lines, card = nil, false
			for _, line := range wrapWords(msg.Text, w, m.mentionCaps(msg)) {
				lines = append(lines, m.highlight(msg, line, m.inkStyle(0)))
			}
		}
	}()
	lines = m.eventCard(msg, w, open)
	card = lines != nil
	if msg.Labels["kind"] != "event" {
		src := []byte(msg.Text)
		r := mdRender{m: m, msg: msg, src: src, more: m.mentionCaps(msg), open: open}
		lines = append(lines, r.blocks(mdParser.Parse(text.NewReader(src)), w)...)
		card = card || r.carded
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	for i, line := range lines { // a bar or a marker in a pane narrower than it
		lines[i] = ansi.Truncate(line, w, "")
	}
	return lines, card
}

// inkStyle is the palette style of an ink.
func (m *Model) inkStyle(k ink) lg.Style {
	st := m.pal.fg(m.pal.text)
	switch {
	case k&inkMuted != 0:
		st = m.pal.fg(m.pal.muted)
	case k&inkLink != 0:
		st = m.pal.fg(m.pal.link).Underline(true)
	case k&inkCode != 0:
		st = m.pal.fg(m.pal.code)
	case k&inkBold != 0:
		st = m.pal.fg(m.pal.bright)
	}
	return st.Bold(k&inkBold != 0).Italic(k&inkItalic != 0)
}

// mdRender draws one message's markdown tree as styled lines.
type mdRender struct {
	m    *Model
	msg  bus.Message
	src  []byte
	more func(string) int
	open bool
	// carded is set once a data block is drawn as a card.
	carded bool
}

// blocks renders parent's child blocks in w columns, a blank row wherever
// the source had one between them.
func (r *mdRender) blocks(parent ast.Node, w int) []string {
	var out []string
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		if len(out) > 0 && n.HasBlankPreviousLines() {
			out = append(out, "")
		}
		out = append(out, r.block(n, w)...)
	}
	return out
}

func (r *mdRender) block(n ast.Node, w int) []string {
	w = max(1, w)
	muted := r.m.pal.fg(r.m.pal.muted)
	switch n := n.(type) {
	case *ast.Paragraph, *ast.TextBlock:
		return r.para(n, w, 0)
	case *ast.Heading:
		return r.para(n, w, inkBold)
	case *ast.ThematicBreak:
		return []string{r.m.pal.fg(r.m.pal.line).Render(strings.Repeat("─", w))}
	case *ast.FencedCodeBlock:
		if out, ok := r.data(n, w); ok {
			return out
		}
		return r.code(n, w)
	case *ast.CodeBlock:
		return r.code(n, w)
	case *ast.HTMLBlock:
		var out []string
		for _, line := range strings.Split(strings.TrimRight(string(n.Text(r.src)), "\n"), "\n") {
			out = append(out, r.plain(line, w)...)
		}
		return out
	case *ast.Blockquote:
		bar := muted.Render("┃ ")
		inner := r.blocks(n, w-2)
		for i := range inner {
			inner[i] = bar + inner[i]
		}
		return inner
	case *ast.List:
		return r.list(n, w)
	}
	if n.ChildCount() > 0 {
		return r.blocks(n, w)
	}
	var out []string
	for i := range n.Lines().Len() {
		seg := n.Lines().At(i)
		out = append(out, r.plain(strings.TrimRight(string(seg.Value(r.src)), "\n"), w)...)
	}
	return out
}

// list renders a bullet or numbered list with hanging indents: each
// item's rows after its first line up under its text.
func (r *mdRender) list(n *ast.List, w int) []string {
	markers := []string{}
	mw := 0
	for i, item := 0, n.FirstChild(); item != nil; i, item = i+1, item.NextSibling() {
		mk := "•"
		if n.IsOrdered() {
			mk = fmt.Sprintf("%d%c", n.Start+i, n.Marker)
		}
		markers = append(markers, mk)
		mw = max(mw, lg.Width(mk)+1)
	}
	mw = min(mw, max(0, w-1))
	var out []string
	for i, item := 0, n.FirstChild(); item != nil; i, item = i+1, item.NextSibling() {
		if i > 0 && item.HasBlankPreviousLines() {
			out = append(out, "")
		}
		inner := r.blocks(item, w-mw)
		if len(inner) == 0 {
			inner = []string{""}
		}
		mk := ansi.Truncate(markers[i], mw, "")
		mk = strings.Repeat(" ", max(0, mw-1-lg.Width(mk))) + mk
		for j, line := range inner {
			pre := strings.Repeat(" ", mw)
			if j == 0 {
				pre = fit(r.m.pal.fg(r.m.pal.muted).Render(mk), mw)
			}
			out = append(out, pre+line)
		}
	}
	return out
}

// code renders a code block verbatim, its whitespace kept: muted, behind a
// faint bar, each line truncated with … rather than wrapped.
func (r *mdRender) code(n ast.Node, w int) []string {
	var lines []string
	for i := range n.Lines().Len() {
		seg := n.Lines().At(i)
		lines = append(lines, strings.TrimRight(string(seg.Value(r.src)), "\r\n"))
	}
	return r.codeLines(lines, w)
}

func (r *mdRender) codeLines(lines []string, w int) []string {
	bar := r.m.pal.fg(r.m.pal.faint).Render("│ ")
	st := r.m.pal.fg(r.m.pal.grey2)
	var out []string
	for _, line := range lines {
		line = strings.ReplaceAll(line, "\t", "    ")
		out = append(out, bar+st.Render(ansi.Truncate(line, max(1, w-2), "…")))
	}
	if len(out) == 0 {
		out = []string{bar}
	}
	return out
}

// plain wraps raw text as a paragraph without parsing it.
func (r *mdRender) plain(s string, w int) []string {
	var p para
	p.add(s, 0)
	return r.wrap(&p, w)
}

// para wraps a block's inline content in w columns; a line break in the
// source breaks the line, as a chat message means it to.
func (r *mdRender) para(n ast.Node, w int, k ink) []string {
	var p para
	r.inlines(n, k, &p)
	return r.wrap(&p, w)
}

func (r *mdRender) wrap(p *para, w int) []string {
	p.br()
	var out []string
	for _, words := range p.lines {
		for _, line := range wrapSpans(words, w, r.more) {
			out = append(out, r.render(line))
		}
	}
	return out
}

// render draws one wrapped line: equal neighbouring inks merge into one
// run, and each run's mentions are pills.
func (r *mdRender) render(line []word) string {
	var runs []span
	push := func(s span) {
		if n := len(runs); n > 0 && runs[n-1].ink == s.ink {
			runs[n-1].text += s.text
			return
		}
		runs = append(runs, s)
	}
	for i, wd := range line {
		if i > 0 {
			k := ink(0)
			if prev := line[i-1]; prev[len(prev)-1].ink == wd[0].ink {
				k = wd[0].ink
			}
			push(span{" ", k})
		}
		for _, s := range wd {
			push(s)
		}
	}
	var b strings.Builder
	for _, s := range runs {
		b.WriteString(r.m.highlight(r.msg, s.text, r.m.inkStyle(s.ink)))
	}
	return b.String()
}

// inlines adds parent's inline content to p in ink k.
func (r *mdRender) inlines(parent ast.Node, k ink, p *para) {
	for c := parent.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			v := c.Value(r.src)
			if k&inkCode == 0 && !c.IsRaw() {
				v = util.UnescapePunctuations(v)
			}
			p.add(string(v), k)
			if c.SoftLineBreak() || c.HardLineBreak() {
				if k&inkCode != 0 {
					p.add(" ", k)
				} else {
					p.br()
				}
			}
		case *ast.String:
			p.add(string(c.Value), k)
		case *ast.CodeSpan:
			r.inlines(c, k|inkCode, p)
		case *ast.Emphasis:
			if c.Level >= 2 {
				r.inlines(c, k|inkBold, p)
			} else {
				r.inlines(c, k|inkItalic, p)
			}
		case *ast.Link:
			r.link(c, string(c.Destination), k, p)
		case *ast.Image:
			r.link(c, string(c.Destination), k, p)
		case *ast.AutoLink:
			p.add(string(c.Label(r.src)), k|inkLink)
		case *ast.RawHTML:
			for i := range c.Segments.Len() {
				seg := c.Segments.At(i)
				p.add(string(seg.Value(r.src)), k)
			}
		default:
			r.inlines(c, k, p)
		}
	}
}

// link adds a link's text, underlined, and its URL, muted, when the two
// differ.
func (r *mdRender) link(n ast.Node, url string, k ink, p *para) {
	from := p.text.Len()
	r.inlines(n, k|inkLink, p)
	if label := strings.TrimSpace(p.text.String()[from:]); url != "" && url != label {
		p.add(" ", k)
		p.add("("+url+")", inkMuted)
	}
}

// para collects a paragraph's words, line by line.
type para struct {
	lines [][]word
	words []word
	cur   word
	text  strings.Builder // everything added, for a link's label
}

func (p *para) add(s string, k ink) {
	p.text.WriteString(s)
	for s != "" {
		i := strings.IndexFunc(s, unicode.IsSpace)
		if i < 0 {
			p.cur = append(p.cur, span{s, k})
			return
		}
		if i > 0 {
			p.cur = append(p.cur, span{s[:i], k})
		}
		p.endWord()
		s = strings.TrimLeftFunc(s[i:], unicode.IsSpace)
	}
}

func (p *para) endWord() {
	if len(p.cur) > 0 {
		p.words, p.cur = append(p.words, p.cur), nil
	}
}

func (p *para) br() {
	p.endWord()
	p.lines, p.words = append(p.lines, p.words), nil
}

// collapse renders msg's body and folds it when longer than collapseRows,
// or by a card, which caps itself, cardRows+1 more: unless the message is
// expanded it keeps that many rows and ends in a muted "▸ N more lines"
// row; expanded, it ends in "▾ collapse". The labels then follow that row.
// A message is expanded while it is selected, unless e pinned it either way.
// Between the two the rows unfold over a few frames, labelled for where they
// are going.
func (m *Model) collapse(msg bus.Message, w int, l look) []string {
	open := m.expanded(msg.ID, l.selected)
	body, card := m.body(msg, w, open)
	limit := collapseRows
	if card {
		limit = collapseRows + cardRows + 1
	}
	m.longIDs[msg.ID] = len(body) > limit
	if len(body) <= limit {
		return body
	}
	row := func(s string) string { return m.pal.fg(m.pal.muted).Render(ansi.Truncate(s, w, "")) }
	n := limit + eased(m.motion.fold(foldKey{msg.ID, l.inThread}, open), len(body)-limit)
	if open {
		return append(body[:n:n], row("▾ collapse"))
	}
	return append(body[:n:n], row(fmt.Sprintf("▸ %d more lines", len(body)-limit)))
}

// expanded is whether a long message shows in full: its pin, else whether
// it is selected.
func (m *Model) expanded(id int64, selected bool) bool {
	if pin, ok := m.pinned[id]; ok {
		return pin
	}
	return selected
}

// togglePin flips the selected message between expanded and collapsed and
// pins it so, whether or not it stays selected.
func (m *Model) togglePin() {
	id := m.selectedID()
	if id == 0 {
		return
	}
	m.pin(id, m.expanded(id, true))
}

func (m *Model) pin(id int64, shown bool) {
	if m.pinned == nil {
		m.pinned = map[int64]bool{}
	}
	m.pinned[id] = !shown
	m.flash = "pinned collapsed"
	if m.pinned[id] {
		m.flash = "pinned expanded"
	}
}
