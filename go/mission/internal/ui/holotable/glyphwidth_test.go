package holotable

import (
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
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

func TestPillCapsByTerminal(t *testing.T) {
	for _, c := range []struct {
		term, prog, tmux, want string
	}{
		{"xterm-rex", "", "", "\ue0b65\ue0b4"},
		{"xterm-ghostty", "", "", "\ue0b65\ue0b4"},
		{"xterm-256color", "", "", "▐5▌"},
		{"tmux-256color", "rex", "1", "▐5▌"},
	} {
		m := &Model{pal: newPalette(true)}
		WithGraphics(env("TERM", c.term, "TERM_PROGRAM", c.prog, "TMUX", c.tmux), nil)(m)
		if got := ansi.Strip(m.roundPill("5")); got != c.want || ansi.StringWidth(got) != 3 || uniseg.StringWidth(got) != 3 {
			t.Errorf("%s: got %q, want %q in three cells", c.term, got, c.want)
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
			if c := strings.Index(row, tagEndLeft); c >= 0 && ansi.StringWidth(row[:c]) < want {
				pills++
			}
		}
		if want <= 0 || pills == 0 {
			t.Fatalf("%dx%d: border column %d, %d sidebar rows with a pill:\n%s", size[0], size[1], want, pills, frame)
		}
	}
}

func TestEveryDrawnGlyphHasOneWidthInEveryTable(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {120, 40}, {50, 30}} {
		for _, keys := range [][]string{nil, {"enter"}, {"?"}, {"ctrl+b"}, {"tab", "j"}} {
			m := seeded(t, size[0], size[1])
			press(m, keys...)
			seen := map[rune]bool{}
			for _, r := range ansi.Strip(m.Render()) {
				if r == '\n' || seen[r] {
					continue
				}
				seen[r] = true
				if unicode.Is(unicode.Co, r) {
					t.Errorf("%dx%d %v: private-use U+%04X", size[0], size[1], keys, r)
				}
				if now, legacy := ansi.StringWidth(string(r)), uniseg.StringWidth(string(r)); now != legacy {
					t.Errorf("%dx%d %v: %q (U+%04X) is %d columns to holotable and %d to Unicode 15 tables such as glibc's and tmux's", size[0], size[1], keys, r, r, now, legacy)
				}
			}
		}
	}
}
