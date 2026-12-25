package frametest

import "testing"

func TestBorderBreaks(t *testing.T) {
	for name, screen := range map[string]string{
		"aligned boxes": "╭──╮╭─╮\n│ab││c│\n├──┤╰─╯\n╰──╯ x \n",
		"a float covering a box edge": "" +
			"╭──────╮\n" +
			"│ side │\n" +
			"│  ╭─ Pick ─╮\n" +
			"│  │ one    │\n" +
			"│  ╰────────╯\n" +
			"│      │\n" +
			"╰──────╯\n",
		"a quote bar in the text":            "╭──────────╮\n│ run it   │\n│ │ go vet │\n│          │\n╰──────────╯\n",
		"a graph joined by step marks":       "✓\n├─╮\n│ ◉\n◌ │\n├─╯\n◌\n",
		"a divider that ends above a footer": "╭─ Pick ────╮\n│ one │ two │\n│ esc close │\n╰───────────╯\n",
	} {
		if b := BorderBreaks(screen); len(b) != 0 {
			t.Errorf("%s breaks: %v", name, b)
		}
	}
	for name, screen := range map[string]string{
		"a border one column off":         "╭───╮\n│ x│\n╰───╯\n",
		"one row of a tall box off":       "╭───╮\n│ x │\n│ x│\n│ x │\n╰───╯\n",
		"a float with one row off":        "╭──────╮\n│  ╭─ Pick ─╮\n│  │ one   │\n│  ╰────────╯\n╰──────╯\n",
		"a shifted edge beside a float":   "╭────────╮\n│ ╭──╮   │\n│ │ab│  │\n│ ╰──╯   │\n╰────────╯\n",
		"a corner with nothing beneath":   "╭───╮\n│ x │\n  x  \n",
		"a floating bottom with no sides": "      \n╰───╯\n",
	} {
		if b := BorderBreaks(screen); len(b) == 0 {
			t.Errorf("%s passes", name)
		}
	}
}
