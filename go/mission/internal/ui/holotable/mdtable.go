package holotable

import (
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
)

const (
	tableGap     = "  "
	tableCellMin = 3
)

func (r *mdRender) table(n *east.Table, w int) []string {
	var rows [][][]word
	for row := n.FirstChild(); row != nil; row = row.NextSibling() {
		k := span{}
		if row.Kind() == east.KindTableHeader {
			k.ink = inkBold
		}
		var cells [][]word
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			cells = append(cells, r.cell(cell, k))
		}
		rows = append(rows, cells)
	}
	widths := make([]int, len(n.Alignments))
	total := len(tableGap) * (len(widths) - 1)
	for i := range widths {
		widths[i] = 1
		for _, cells := range rows {
			if i < len(cells) {
				widths[i] = max(widths[i], r.lineWidth(cells[i]))
			}
		}
		total += widths[i]
	}
	if !narrowColumns(widths, total-w) {
		return r.stackedRows(rows, w)
	}
	rule := func(c string) string {
		cols := make([]string, len(widths))
		for i, cw := range widths {
			cols[i] = strings.Repeat(c, cw)
		}
		return r.m.pal.fg(r.m.pal.faint).Render(strings.Join(cols, tableGap))
	}
	var body [][]string
	tall := false
	for _, cells := range rows {
		lines := r.tableRow(cells, widths, n.Alignments)
		body = append(body, lines)
		tall = tall || len(body) > 1 && len(lines) > 1
	}
	var out []string
	for i, lines := range body {
		out = append(out, lines...)
		if i == 0 {
			out = append(out, rule("─"))
		} else if tall && i < len(body)-1 {
			out = append(out, rule("┈"))
		}
	}
	return out
}

func (r *mdRender) cell(n ast.Node, k span) []word {
	var p para
	r.inlines(n, k, &p)
	p.endWord()
	return p.words
}

func (r *mdRender) lineWidth(words []word) int {
	n := max(0, len(words)-1)
	for _, wd := range words {
		n += wd.width(r.more)
	}
	return n
}

func narrowColumns(widths []int, over int) bool {
	for over > 0 {
		wide, next := 0, tableCellMin
		for i, w := range widths {
			if w > widths[wide] {
				wide = i
			}
		}
		for i, w := range widths {
			if i != wide {
				next = max(next, w)
			}
		}
		if widths[wide] <= tableCellMin {
			return false
		}
		cut := min(over, max(1, widths[wide]-next))
		widths[wide] -= cut
		over -= cut
	}
	return true
}

func (r *mdRender) tableRow(cells [][]word, widths []int, align []east.Alignment) []string {
	wrapped := make([][]string, len(widths))
	high := 1
	for i, w := range widths {
		if i < len(cells) {
			for _, line := range wrapSpans(cells[i], w, r.more) {
				wrapped[i] = append(wrapped[i], r.render(line))
			}
		}
		high = max(high, len(wrapped[i]))
	}
	out := make([]string, high)
	for j := range out {
		cols := make([]string, len(widths))
		for i, w := range widths {
			line := ""
			if j < len(wrapped[i]) {
				line = wrapped[i][j]
			}
			left := 0
			switch room := max(0, w-lg.Width(line)); align[i] {
			case east.AlignRight:
				left = room
			case east.AlignCenter:
				left = room / 2
			}
			cols[i] = fit(strings.Repeat(" ", left)+line, w)
		}
		out[j] = strings.Join(cols, tableGap)
	}
	return out
}

func (r *mdRender) stackedRows(rows [][][]word, w int) []string {
	dot := word{{text: "·", ink: inkMuted}}
	var out []string
	for _, cells := range rows {
		var line []word
		for i, words := range cells {
			if i > 0 {
				line = append(line, dot)
			}
			line = append(line, words...)
		}
		for _, l := range wrapSpans(line, w, r.more) {
			out = append(out, r.render(l))
		}
	}
	return out
}
