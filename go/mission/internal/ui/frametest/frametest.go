package frametest

import (
	"fmt"
	"strings"

	"github.com/rivo/uniseg"
)

const (
	up    = "│┤├╯╰┼┴"
	down  = "│┤├╮╭┼┬"
	joint = "┤├╯╰╮╭┼┴┬"
	nodes = "✓✗◉↺◌"
)

type grid []map[int]rune

type box struct{ top, bottom, left, right int }

func BorderBreaks(screen string) []string {
	g := cells(screen)
	boxes := g.wholeBoxes()
	var out []string
	for row := range g {
		for col, r := range g[row] {
			if strings.ContainsRune(up, r) && row > 0 && !meets(g[row-1][col], down) &&
				g.framed(row, col) && !covered(boxes, row, row-1, col) {
				out = append(out, fmt.Sprintf("row %d column %d: %c has %q above", row, col, r, g[row-1][col]))
			}
			if strings.ContainsRune(down, r) && row+1 < len(g) && !meets(g[row+1][col], up) &&
				g.framed(row, col) && !covered(boxes, row, row+1, col) {
				out = append(out, fmt.Sprintf("row %d column %d: %c has %q below", row, col, r, g[row+1][col]))
			}
		}
	}
	return out
}

func cells(screen string) grid {
	var g grid
	for _, row := range strings.Split(strings.TrimRight(screen, "\n"), "\n") {
		cells, col := map[int]rune{}, 0
		for _, r := range row {
			cells[col] = r
			col += uniseg.StringWidth(string(r))
		}
		g = append(g, cells)
	}
	return g
}

func meets(r rune, set string) bool { return r == '─' || strings.ContainsRune(set+nodes, r) }

func (g grid) framed(row, col int) bool {
	if g[row][col] != '│' {
		return true
	}
	for _, step := range []int{-1, 1} {
		i := row
		for i >= 0 && i < len(g) && g[i][col] == '│' {
			i += step
		}
		if i < 0 || i >= len(g) || strings.ContainsRune(joint, g[i][col]) {
			return true
		}
	}
	return false
}

func (g grid) wholeBoxes() []box {
	var out []box
	for top := range g {
		for left, r := range g[top] {
			if r != '╭' {
				continue
			}
			bottom := g.edge(top, left, "│├", '╰')
			if bottom < 0 {
				continue
			}
			for right, r := range g[top] {
				if r == '╮' && right > left && g[bottom][right] == '╯' && g.edge(top, right, "│┤", '╯') == bottom {
					out = append(out, box{top, bottom, left, right})
				}
			}
		}
	}
	return out
}

func (g grid) edge(top, col int, side string, corner rune) int {
	for row := top + 1; row < len(g); row++ {
		switch r := g[row][col]; {
		case r == corner:
			return row
		case !strings.ContainsRune(side, r):
			return -1
		}
	}
	return -1
}

func covered(boxes []box, row, next, col int) bool {
	for _, b := range boxes {
		if b.holds(next, col) && !b.holds(row, col) {
			return true
		}
	}
	return false
}

func (b box) holds(row, col int) bool {
	return row >= b.top && row <= b.bottom && col >= b.left && col <= b.right
}
