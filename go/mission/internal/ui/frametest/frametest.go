package frametest

import (
	"fmt"
	"strings"

	"github.com/rivo/uniseg"
)

func BorderBreaks(screen string) []string {
	const up, down = "│┤├╯╰┼┴", "│┤├╮╭┼┬"
	var grid []map[int]rune
	for _, row := range strings.Split(strings.TrimRight(screen, "\n"), "\n") {
		cells, col := map[int]rune{}, 0
		for _, r := range row {
			cells[col] = r
			col += uniseg.StringWidth(string(r))
		}
		grid = append(grid, cells)
	}
	meets := func(r rune, set string) bool { return r == '─' || strings.ContainsRune(set, r) }
	var out []string
	for i, cells := range grid {
		for col, r := range cells {
			if i > 0 && strings.ContainsRune(up, r) && !meets(grid[i-1][col], down) {
				out = append(out, fmt.Sprintf("row %d column %d: %c has %q above", i, col, r, grid[i-1][col]))
			}
			if i+1 < len(grid) && strings.ContainsRune(down, r) && !meets(grid[i+1][col], up) {
				out = append(out, fmt.Sprintf("row %d column %d: %c has %q below", i, col, r, grid[i+1][col]))
			}
		}
	}
	return out
}
