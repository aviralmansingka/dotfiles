package holotable

import (
	"bytes"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	lg "charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"mission.local/prototype/internal/ports/bus"
)

// collapseRows is how many body rows a long message shows until it is
// selected or pinned open; the rest is "▸ N more lines".
const collapseRows = 6

const delimitersMost = 4000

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
	url  string
}

func (s span) sameRun(o span) bool { return s.ink == o.ink && s.url == o.url }

func (s span) with(text string) span { return span{text, s.ink, s.url} }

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
		if n < len(s.text) {
			head = append(head, wd[:i]...)
			if n > 0 {
				head = append(head, s.with(s.text[:n]))
			}
			return head, append(word{s.with(s.text[n:])}, wd[i+1:]...)
		}
		n -= len(s.text)
	}
	return wd, nil
}

func (wd word) start(w int) string {
	var b strings.Builder
	for _, s := range wd {
		for text := s.text; text != ""; {
			n := min(len(text), 4*w+16)
			for n < len(text) && !utf8.RuneStart(text[n]) {
				n++
			}
			b.WriteString(text[:n])
			text = text[n:]
			if b.Len() > 4*w && lg.Width(b.String()) > w+1 {
				return b.String()
			}
		}
	}
	return b.String()
}

// truncate cuts wd to w columns, the tail included, as ansi.Truncate does.
func (wd word) truncate(w int, tail string) word {
	plain := wd.String()
	if lg.Width(plain) <= w {
		return wd
	}
	head, _ := wd.split(len(ansi.Truncate(plain, max(0, w-lg.Width(tail)), "")))
	if tail != "" {
		k := wd[0]
		if len(head) > 0 {
			k = head[len(head)-1]
		}
		head = append(head, k.with(tail))
	}
	return head
}

func (wd word) runs() []span {
	var out []span
	for _, s := range wd {
		if n := len(out); n > 0 && out[n-1].sameRun(s) {
			out[n-1].text += s.text
			continue
		}
		out = append(out, s)
	}
	return out
}

func (wd word) width(more func(string) int) int {
	n := lg.Width(wd.String())
	if more == nil {
		return n
	}
	for _, s := range wd.runs() {
		if s.ink&inkCode == 0 {
			n += more(s.text)
		}
	}
	return n
}

// wrapSpans is wrapWords over styled words: one paragraph's words wrapped
// to w columns, a line being the words joined by single spaces. It always
// returns at least one line.
func wrapSpans(words []word, w int, more func(string) int) [][]word {
	width := func(wd word) int { return wd.width(more) }
	var out [][]word
	var line []word
	lineW := 0
	for _, wd := range words {
		if s := wd.String(); strings.HasPrefix(s, "@") && wd[0].ink&inkCode == 0 && width(wd) > w && w > 1 {
			if len(line) > 0 {
				out = append(out, line)
			}
			out, line, lineW = append(out, []word{wd.truncate(max(1, w-width(wd)+lg.Width(s)), "…")}), nil, 0
			continue
		}
		for start := wd.start(w); lg.Width(start) > w; start = wd.start(w) {
			if len(line) > 0 {
				out, line, lineW = append(out, line), nil, 0
			}
			n := len(ansi.Truncate(start, w, ""))
			if n == 0 { // a wide rune in a one-column pane
				_, n = utf8.DecodeRuneInString(start)
			}
			var head word
			head, wd = wd.split(n)
			out = append(out, []word{head})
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

var mdParser = goldmark.New(goldmark.WithExtensions(extension.Table, extension.TaskList)).Parser()

// body renders msg's text as markdown in w columns: one styled line per
// row, none wider than w. open draws data blocks in full. card is whether
// any of it is a card, which bounds itself. Should the renderer ever fail,
// the text is drawn plain, so no message is lost to its markup.
func (m *Model) body(msg bus.Message, w int, open bool) (lines []string, card bool) {
	msg.Text = clean(msg.Text)
	if m.raw[msg.ID] {
		return m.rawLines(msg.Text, w), false
	}
	source := msg.Text
	msg = m.crewText(msg)
	defer func() {
		if recover() != nil {
			lines, card = m.plainLines(msg, w), false
		}
	}()
	lines = m.eventCard(msg, w, open)
	card = lines != nil
	if msg.Labels["kind"] != "event" {
		src := []byte(source)
		if tangled(source) {
			lines = append(lines, m.plainLines(msg, w)...)
		} else if doc := mdParser.Parse(text.NewReader(src)); isPlain(doc, src) {
			lines = append(lines, m.plainLines(msg, w)...)
		} else {
			r := mdRender{m: m, msg: msg, src: src, more: m.mentionCaps(msg), open: open}
			lines = append(lines, r.blocks(doc, w)...)
			card = card || r.carded
		}
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	for i, line := range lines { // a bar or a marker in a pane narrower than it
		lines[i] = ansi.Truncate(line, w, "")
	}
	return lines, card
}

func (m *Model) plainLines(msg bus.Message, w int) []string {
	var out []string
	for _, line := range wrapWords(strings.Trim(msg.Text, "\n"), w, m.mentionCaps(msg)) {
		out = append(out, m.highlight(msg, line, m.inkStyle(0)))
	}
	return out
}

func (m *Model) rawLines(text string, w int) []string {
	text = strings.ReplaceAll(strings.TrimRight(text, "\n"), "\t", strings.Repeat(" ", tabWidth))
	var out []string
	for _, line := range strings.Split(ansi.Hardwrap(text, max(1, w), true), "\n") {
		out = append(out, m.inkStyle(0).Render(line))
	}
	return out
}

func tangled(source string) bool {
	return slices.ContainsFunc(strings.Split(source, "\n\n"), func(block string) bool {
		return strings.Count(block, "*")+strings.Count(block, "_") > delimitersMost
	})
}

func isPlain(doc ast.Node, src []byte) bool {
	if !doc.HasChildren() || !bytes.Equal(util.UnescapePunctuations(src), src) {
		return false
	}
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if n.Kind() != ast.KindParagraph {
			return false
		}
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			if c.Kind() != ast.KindText {
				return false
			}
		}
	}
	return true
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
		if len(out) > 0 && (n.HasBlankPreviousLines() || n.Kind() == east.KindTable) {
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
	case *east.Table:
		return r.table(n, w)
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
		if box := taskBox(item); box != nil {
			mk = taskGlyph(box)
		}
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
				st := r.m.pal.fg(r.m.pal.muted)
				if box := taskBox(item); box != nil && box.IsChecked && !n.IsOrdered() {
					st = r.m.pal.fg(r.m.pal.accent)
				}
				pre = fit(st.Render(mk), mw)
			}
			out = append(out, pre+line)
		}
	}
	return out
}

func taskBox(item ast.Node) *east.TaskCheckBox {
	if item == nil || item.FirstChild() == nil {
		return nil
	}
	box, _ := item.FirstChild().FirstChild().(*east.TaskCheckBox)
	return box
}

func taskGlyph(box *east.TaskCheckBox) string {
	if box.IsChecked {
		return "✓"
	}
	return "☐"
}

// code renders a code block verbatim, its whitespace kept: in its language's
// colours, else muted, behind a faint bar, each line truncated with … rather than wrapped.
func (r *mdRender) code(n ast.Node, w int) []string {
	var lines []string
	for i := range n.Lines().Len() {
		seg := n.Lines().At(i)
		lines = append(lines, strings.TrimRight(string(seg.Value(r.src)), "\r\n"))
	}
	lang := ""
	if fence, ok := n.(*ast.FencedCodeBlock); ok {
		lang = string(fence.Language(r.src))
	}
	return r.codeLines(lines, lang, w)
}

func (r *mdRender) codeLines(lines []string, lang string, w int) []string {
	bar := r.m.pal.fg(r.m.pal.faint).Render("│ ")
	st := r.m.pal.fg(r.m.pal.grey2)
	src := strings.ReplaceAll(strings.Join(lines, "\n"), "\t", strings.Repeat(" ", tabWidth))
	lang, _, _ = strings.Cut(lang, "#")
	var out []string
	if lexer := lexers.Get(lang); lang != "" && lexer != nil && len(src) <= syntaxMost {
		for _, line := range r.m.syntax(src, lexer) {
			out = append(out, bar+ansi.Truncate(line, max(1, w-2), "…"))
		}
	} else if len(lines) > 0 {
		for _, line := range strings.Split(src, "\n") {
			out = append(out, bar+st.Render(ansi.Truncate(line, max(1, w-2), "…")))
		}
	}
	if len(out) == 0 {
		out = []string{bar}
	}
	return out
}

// plain wraps raw text as a paragraph without parsing it.
func (r *mdRender) plain(s string, w int) []string {
	var p para
	p.add(r.crew(s), span{})
	return r.wrap(&p, w)
}

func (r *mdRender) crew(s string) string {
	msg := r.msg
	msg.Text = s
	return r.m.crewText(msg).Text
}

// para wraps a block's inline content in w columns; a line break in the
// source breaks the line, as a chat message means it to.
func (r *mdRender) para(n ast.Node, w int, k ink) []string {
	var p para
	r.inlines(n, span{ink: k}, &p)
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
	var all word
	for i, wd := range line {
		if i > 0 {
			gap := span{text: " "}
			if prev := line[i-1]; prev[len(prev)-1].sameRun(wd[0]) {
				gap = wd[0].with(" ")
			}
			all = append(all, gap)
		}
		all = append(all, wd...)
	}
	var b strings.Builder
	for _, s := range all.runs() {
		st := r.m.inkStyle(s.ink)
		if s.url != "" {
			st = st.Hyperlink(s.url)
		}
		if s.ink&inkCode != 0 {
			b.WriteString(r.m.markFound(r.msg, s.text, st))
		} else {
			b.WriteString(r.m.highlight(r.msg, s.text, st))
		}
	}
	return b.String()
}

func (s span) or(k ink) span { return span{s.text, s.ink | k, s.url} }

func webURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !slices.Contains([]string{"http", "https", "mailto"}, u.Scheme) {
		return ""
	}
	return u.String()
}

// inlines adds parent's inline content to p in the style of k.
func (r *mdRender) inlines(parent ast.Node, k span, p *para) {
	for c := parent.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			v := c.Value(r.src)
			if k.ink&inkCode == 0 && !c.IsRaw() {
				v = util.UnescapePunctuations(v)
			}
			if k.ink&inkCode == 0 {
				v = []byte(r.crew(string(v)))
			}
			p.add(string(v), k)
			if c.SoftLineBreak() || c.HardLineBreak() {
				if k.ink&inkCode != 0 {
					p.add(" ", k)
				} else {
					p.br()
				}
			}
		case *ast.String:
			p.add(string(c.Value), k)
		case *ast.CodeSpan:
			r.inlines(c, k.or(inkCode), p)
		case *ast.Emphasis:
			if c.Level >= 2 {
				r.inlines(c, k.or(inkBold), p)
			} else {
				r.inlines(c, k.or(inkItalic), p)
			}
		case *ast.Link:
			r.link(c, string(c.Destination), k, p)
		case *ast.Image:
			r.link(c, string(c.Destination), k, p)
		case *ast.AutoLink:
			link := k.or(inkLink)
			link.url = webURL(string(c.URL(r.src)))
			if c.AutoLinkType == ast.AutoLinkEmail {
				link.url = webURL("mailto:" + string(c.URL(r.src)))
			}
			p.add(string(c.Label(r.src)), link)
		case *east.TaskCheckBox:
			if item := parent.Parent(); item != nil {
				if list, ok := item.Parent().(*ast.List); ok && list.IsOrdered() {
					p.add(taskGlyph(c)+" ", k)
				}
			}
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
func (r *mdRender) link(n ast.Node, url string, k span, p *para) {
	from := p.text.Len()
	target := webURL(url)
	label := k.or(inkLink)
	label.url = target
	r.inlines(n, label, p)
	if shown := strings.TrimSpace(p.text.String()[from:]); url != "" && url != shown {
		p.add(" ", k)
		p.add("("+url+")", span{ink: inkMuted, url: target})
	}
}

// para collects a paragraph's words, line by line.
type para struct {
	lines [][]word
	words []word
	cur   word
	text  strings.Builder // everything added, for a link's label
}

func (p *para) add(s string, k span) {
	p.text.WriteString(s)
	for s != "" {
		i := strings.IndexFunc(s, unicode.IsSpace)
		if i < 0 {
			p.cur = append(p.cur, k.with(s))
			return
		}
		if i > 0 {
			p.cur = append(p.cur, k.with(s[:i]))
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
	open := m.expanded(msg.ID, l.selected || l.chat)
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

func (m *Model) toggleRaw() {
	id := m.selectedID()
	if id == 0 {
		m.flash = "select a message to show its raw text"
		return
	}
	if m.raw[id] {
		delete(m.raw, id)
		m.flash = "rendered text"
		return
	}
	m.raw[id] = true
	m.flash = "raw text; space Z renders it again"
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
