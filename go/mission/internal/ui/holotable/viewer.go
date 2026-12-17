package holotable

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

const (
	kindImage    = "image"
	kindCode     = "code"
	kindMarkdown = "markdown"
	kindJSON     = "json"
	kindTable    = "table"
	kindPDF      = "pdf"
	kindOther    = "other"

	viewTextMost  = 1 << 20
	viewLinesMost = 5000
	tabWidth      = 4
	viewPxMost    = 1600
)

type viewer struct {
	file    bus.Attachment
	kind    string
	data    []byte
	img     image.Image
	px      image.Point
	err     error
	loading bool
	off     int
	lines   []string
	linesW  int
	linesH  int
	linesOf bool
	placed  string
}

type viewerLoadedMsg struct {
	sha  string
	data []byte
	img  image.Image
	px   image.Point
	err  error
}

func fileKind(f bus.Attachment, data []byte) string {
	ext := strings.ToLower(filepath.Ext(f.Name))
	ct, _, _ := strings.Cut(f.ContentType, ";")
	switch {
	case isImage(f.Name, ct):
		return kindImage
	case ext == ".md" || ext == ".markdown" || ct == "text/markdown":
		return kindMarkdown
	case ext == ".json" || ct == "application/json":
		return kindJSON
	case ext == ".csv" || ext == ".tsv" || ct == "text/csv" || ct == "text/tab-separated-values":
		return kindTable
	case ext == ".pdf" || ct == "application/pdf":
		return kindPDF
	}
	head := data[:min(len(data), 8192)]
	if strings.HasPrefix(ct, "text/") || utf8.Valid(head) && !bytes.Contains(head, []byte{0}) {
		return kindCode
	}
	return kindOther
}

func (m *Model) viewFile(f bus.Attachment) tea.Cmd {
	path := m.attachmentPath(f)
	m.viewer = &viewer{file: f, loading: true}
	return func() tea.Msg {
		stored, err := path()
		if err != nil {
			return viewerLoadedMsg{sha: f.SHA256, err: err}
		}
		data, err := os.ReadFile(stored)
		out := viewerLoadedMsg{sha: f.SHA256, data: data, err: err}
		if err == nil && isImage(f.Name, f.ContentType) {
			if out.img, out.err = decodeImage(data); out.err == nil {
				out.px = out.img.Bounds().Size()
				out.img = shrink(out.img, viewPxMost)
			}
		}
		return out
	}
}

func (m *Model) viewerLoaded(v viewerLoadedMsg) tea.Cmd {
	vw := m.viewer
	if vw == nil || vw.file.SHA256 != v.sha {
		return nil
	}
	vw.loading, vw.data, vw.img, vw.px, vw.err = false, v.data, v.img, v.px, v.err
	vw.kind = fileKind(vw.file, v.data)
	if vw.kind == kindImage && vw.img == nil {
		vw.kind = kindOther
	}
	vw.linesOf = false
	return nil
}

func (m *Model) closeViewer() tea.Cmd {
	placed := m.viewer != nil && m.viewer.placed != ""
	m.viewer = nil
	if !placed {
		return nil
	}
	return tea.ClearScreen
}

func (m *Model) viewerKey(msg tea.KeyPressMsg) tea.Cmd {
	if key := msg.String(); key == "ctrl+c" {
		return tea.Quit
	}
	act, pending := resolve(m.pending, msg)
	m.pending = pending
	vw := m.viewer
	rows := m.viewerRows()
	switch act {
	case actBack, actEscape:
		return m.closeViewer()
	case actGoLink:
		return m.openFile(vw.file)
	case actDown:
		vw.off++
	case actUp:
		vw.off--
	case actHalfDown:
		vw.off += rows / 2
	case actHalfUp:
		vw.off -= rows / 2
	case actTop:
		vw.off = 0
	case actBottom:
		vw.off = 1 << 30
	}
	return nil
}

func (m *Model) viewerMouse(msg tea.MouseMsg) tea.Cmd {
	switch v := msg.(type) {
	case tea.MouseWheelMsg:
		if v.Button == tea.MouseWheelDown {
			m.viewer.off += 3
		} else if v.Button == tea.MouseWheelUp {
			m.viewer.off -= 3
		}
	case tea.MouseReleaseMsg:
		if v.Y == 0 && v.X < 3 && m.phone() {
			return m.closeViewer()
		}
	}
	return nil
}

func (m *Model) viewerRows() int { return max(1, m.height-2) }

func (m *Model) viewerW() int {
	if m.phone() {
		return max(1, m.width-2)
	}
	return max(1, m.width-4)
}

func (m *Model) syncViewer() {
	vw := m.viewer
	if vw == nil {
		return
	}
	cw, rows := m.viewerW(), m.viewerRows()
	if !vw.linesOf || vw.linesW != cw || vw.linesH != rows {
		vw.lines, vw.linesW, vw.linesH, vw.linesOf = m.viewerLines(cw, rows), cw, rows, true
	}
	vw.off = max(0, min(vw.off, len(vw.lines)-rows))
}

func (m *Model) placement() tea.Cmd {
	vw := m.viewer
	if vw == nil || vw.img == nil || vw.kind != kindImage || m.gfx.proto != protoITerm {
		return nil
	}
	cols, rows := fitCells(vw.img, m.viewerW(), m.viewerRows()-1)
	row, col := 1, 2
	if m.phone() {
		col = 1
	}
	key := fmt.Sprintf("%d,%d,%d,%d", row, col, cols, rows)
	if vw.placed == key {
		return nil
	}
	vw.placed = key
	return tea.Raw(iTermImage(vw.img, row, col, cols, rows))
}

func (m *Model) viewerLines(cw, rows int) []string {
	vw := m.viewer
	mu := m.pal.fg(m.pal.muted)
	switch {
	case vw.loading:
		return []string{mu.Render("Loading…")}
	case vw.err != nil:
		return append([]string{m.pal.fg(m.pal.alert).Render(clip("✗ "+vw.err.Error(), cw)), ""}, m.metaRows(cw)...)
	}
	switch vw.kind {
	case kindImage:
		caption := mu.Render(clip(fmt.Sprintf("%d×%d · %s", vw.px.X, vw.px.Y, sizeText(vw.file.Size)), cw))
		switch m.gfx.proto {
		case protoITerm:
			_, h := fitCells(vw.img, cw, rows-1)
			return append(make([]string, h), caption)
		case protoKitty:
			c, h := fitCells(vw.img, cw, rows-1)
			return append(m.picture(vw.file.SHA256+"#view", vw.img, c, h), caption)
		}
		return append(halfBlocks(vw.img, cw, rows-1, m.backdrop()), caption)
	case kindMarkdown:
		lines, _ := m.body(bus.Message{Text: string(vw.data[:min(len(vw.data), viewTextMost)])}, cw, true)
		return lines
	case kindJSON:
		var pretty bytes.Buffer
		if json.Indent(&pretty, vw.data, "", "  ") == nil {
			return m.codeLines(pretty.Bytes(), "x.json", cw)
		}
		return m.codeLines(vw.data, vw.file.Name, cw)
	case kindTable:
		if t := m.tableLines(cw); t != nil {
			return t
		}
		return m.codeLines(vw.data, vw.file.Name, cw)
	case kindCode:
		return m.codeLines(vw.data, vw.file.Name, cw)
	case kindPDF:
		return m.pdfLines(cw)
	}
	return append(m.metaRows(cw), m.hexRows(cw)...)
}

func (m *Model) backdrop() color.Color {
	if m.dark {
		return lg.Color(gbBg0)
	}
	return lg.Color(gbLBg0)
}

func (m *Model) metaRows(cw int) []string {
	f := m.viewer.file
	ct := f.ContentType
	if ct == "" {
		ct = "unknown"
	}
	return m.fieldRows([]field{
		{"name", f.Name},
		{"size", fmt.Sprintf("%s (%d bytes)", sizeText(f.Size), f.Size)},
		{"type", ct},
		{"sha256", f.SHA256},
	}, cw)
}

func (m *Model) hexRows(cw int) []string {
	data := m.viewer.data
	per := 16
	for per > 4 && 10+3*per+2+per > cw {
		per /= 2
	}
	mu, txt := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.code)
	out := []string{""}
	for i := 0; i < min(len(data), 16*per); i += per {
		row := data[i:min(len(data), i+per)]
		var hx, asc strings.Builder
		for j := range per {
			if j < len(row) {
				fmt.Fprintf(&hx, "%02x ", row[j])
				c := row[j]
				if c < 0x20 || c > 0x7e {
					c = '.'
				}
				asc.WriteByte(c)
			} else {
				hx.WriteString("   ")
			}
		}
		out = append(out, ansi.Truncate(mu.Render(fmt.Sprintf("%08x  ", i))+txt.Render(hx.String())+" "+mu.Render(asc.String()), cw, ""))
	}
	return append(out, "", mu.Render(clip("o opens it in the default app", cw)))
}

var (
	pdfVersion = regexp.MustCompile(`^%PDF-(\d\.\d)`)
	pdfPage    = regexp.MustCompile(`/Type\s*/Page[^s]`)
	pdfTitle   = regexp.MustCompile(`/Title\s*\(([^)]*)\)`)
)

func (m *Model) pdfLines(cw int) []string {
	data := m.viewer.data
	fields := []field{{"name", m.viewer.file.Name}, {"size", sizeText(m.viewer.file.Size)}}
	if v := pdfVersion.FindSubmatch(data); v != nil {
		fields = append(fields, field{"version", "PDF " + string(v[1])})
	}
	if n := len(pdfPage.FindAllIndex(data, -1)); n > 0 {
		fields = append(fields, field{"pages", json.Number(strconv.Itoa(n))})
	}
	if t := pdfTitle.FindSubmatch(data); t != nil && utf8.Valid(t[1]) {
		fields = append(fields, field{"title", string(t[1])})
	}
	fields = append(fields, field{"sha256", m.viewer.file.SHA256})
	mu := m.pal.fg(m.pal.muted)
	return append(m.fieldRows(fields, cw), "", mu.Render(clip("No text preview for PDF.", cw)), mu.Render(clip("o opens it in the default app", cw)))
}

func (m *Model) codeLines(data []byte, name string, cw int) []string {
	src := strings.ReplaceAll(string(data[:min(len(data), viewTextMost)]), "\t", strings.Repeat(" ", tabWidth))
	src = strings.TrimSuffix(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	lines := m.syntax(src, name)
	if len(lines) > viewLinesMost {
		lines = lines[:viewLinesMost]
	}
	numW := len(strconv.Itoa(len(lines)))
	gutterW := numW + 2
	mu := m.pal.fg(m.pal.faint)
	textW := max(1, cw-gutterW)
	var out []string
	for i, line := range lines {
		parts := strings.Split(ansi.Hardwrap(line, textW, true), "\n")
		for j, p := range parts {
			num := strings.Repeat(" ", numW)
			if j == 0 {
				num = fmt.Sprintf("%*d", numW, i+1)
			}
			out = append(out, mu.Render(num)+"  "+p)
		}
	}
	return out
}

func (m *Model) syntax(src, name string) []string {
	lexer := lexers.Match(name)
	if lexer == nil {
		lexer = lexers.Analyse(src)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	style := styles.Get("gruvbox")
	if !m.dark {
		style = styles.Get("gruvbox-light")
	}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, src)
	if err != nil {
		return strings.Split(src, "\n")
	}
	lines := []string{""}
	for tok := it(); tok != chroma.EOF; tok = it() {
		e := style.Get(tok.Type)
		st := m.pal.fg(m.pal.text)
		if e.Colour.IsSet() {
			st = lg.NewStyle().Foreground(lg.Color(e.Colour.String()))
		}
		st = st.Bold(e.Bold == chroma.Yes).Italic(e.Italic == chroma.Yes)
		for i, part := range strings.Split(tok.Value, "\n") {
			if i > 0 {
				lines = append(lines, "")
			}
			if part != "" {
				lines[len(lines)-1] += st.Render(part)
			}
		}
	}
	return lines
}

func (m *Model) tableLines(cw int) []string {
	vw := m.viewer
	r := csv.NewReader(bytes.NewReader(vw.data[:min(len(vw.data), viewTextMost)]))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	if strings.EqualFold(filepath.Ext(vw.file.Name), ".tsv") || strings.HasPrefix(vw.file.ContentType, "text/tab-separated-values") {
		r.Comma = '\t'
	}
	recs, err := r.ReadAll()
	if err != nil || len(recs) == 0 {
		return nil
	}
	recs = recs[:min(len(recs), viewLinesMost)]
	n := 0
	for _, rec := range recs {
		n = max(n, len(rec))
	}
	widths := make([]int, n)
	for _, rec := range recs {
		for i, c := range rec {
			widths[i] = max(widths[i], min(30, lg.Width(c)))
		}
	}
	total := func() int {
		t := 2 * (n - 1)
		for _, w := range widths {
			t += w
		}
		return t
	}
	for total() > cw {
		wide := 0
		for i, w := range widths {
			if w > widths[wide] {
				wide = i
			}
		}
		if widths[wide] <= 3 {
			break
		}
		widths[wide]--
	}
	head, cell, rule := m.inkStyle(inkBold), m.pal.fg(m.pal.text), m.pal.fg(m.pal.line)
	row := func(rec []string, st lg.Style) string {
		var cols []string
		for i := range n {
			c := ""
			if i < len(rec) {
				c = strings.Join(strings.Fields(rec[i]), " ")
			}
			cols = append(cols, st.Render(fit(clip(c, widths[i]), widths[i])))
		}
		return ansi.Truncate(strings.Join(cols, "  "), cw, "")
	}
	out := []string{row(recs[0], head), rule.Render(strings.Repeat("─", min(cw, total())))}
	for _, rec := range recs[1:] {
		out = append(out, row(rec, cell))
	}
	return out
}

func (m *Model) viewerFrame() string {
	vw := m.viewer
	f := vw.file
	rows, cw := m.viewerRows(), m.viewerW()
	body := make([]string, rows)
	for i := range body {
		if j := vw.off + i; j < len(vw.lines) {
			body[i] = vw.lines[j]
		}
	}
	note := "q close · o open"
	if len(vw.lines) > rows {
		note = fmt.Sprintf("%d–%d of %d · j/k · ", vw.off+1, min(len(vw.lines), vw.off+rows), len(vw.lines)) + note
	}
	mu := m.pal.fg(m.pal.muted)
	title := f.Name + " · " + sizeText(f.Size)
	if !m.phone() {
		box := strings.Split(m.box(m.width, m.height, title, strings.Join(body, "\n"), true), "\n")
		box[len(box)-1] = m.bottomEdge(m.width, mu.Render(note), true)
		return strings.Join(box, "\n")
	}
	head := " " + m.pal.fg(m.pal.accent).Bold(true).Render("‹") + " " + m.titleStyle(true).Render(title)
	lines := []string{fit(head, m.width)}
	for _, b := range body {
		lines = append(lines, " "+fit(b, cw)+" ")
	}
	return strings.Join(append(lines, fit(" "+mu.Render(note), m.width)), "\n")
}
