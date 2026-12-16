package holotable

import (
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

func sidebarBorderColumn(row string) int {
	col := 0
	for _, r := range row {
		if col > 0 && strings.ContainsRune("│╮┤╯", r) {
			return col
		}
		col += ansi.StringWidth(string(r))
	}
	return -1
}

func TestPillCapsAreNotPrivateUseGlyphs(t *testing.T) {
	for _, g := range []string{pillCapLeft, pillCapRight, tagEndLeft, tagEndRight} {
		for _, r := range g {
			if unicode.Is(unicode.Co, r) {
				t.Errorf("%q (U+%04X) is a private-use codepoint: its width is up to the font and the terminal", g, r)
			}
		}
	}
}

func TestSidebarBorderColumnIsTheSameOnEveryRow(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {120, 40}} {
		m := seeded(t, size[0], size[1])
		frame := ansi.Strip(m.Render())
		rows := strings.Split(frame, "\n")
		if len(rows) != size[1] {
			t.Fatalf("%dx%d: %d rows", size[0], size[1], len(rows))
		}
		want := sidebarBorderColumn(rows[0])
		pills := 0
		for i, row := range rows {
			if w := ansi.StringWidth(row); w != size[0] {
				t.Errorf("%dx%d row %d is %d wide: %q", size[0], size[1], i, w, row)
			}
			for _, r := range row {
				if unicode.Is(unicode.Co, r) {
					t.Errorf("%dx%d row %d draws private-use U+%04X: %q", size[0], size[1], i, r, row)
				}
			}
			if got := sidebarBorderColumn(row); got != want {
				t.Errorf("%dx%d row %d: sidebar border at column %d, row 0 has it at %d: %q", size[0], size[1], i, got, want, row)
			}
			if c := strings.Index(row, pillCapLeft); c >= 0 && ansi.StringWidth(row[:c]) < want {
				pills++
			}
		}
		if want <= 0 || pills == 0 {
			t.Fatalf("%dx%d: border column %d, %d sidebar rows with a pill:\n%s", size[0], size[1], want, pills, frame)
		}
	}
}
