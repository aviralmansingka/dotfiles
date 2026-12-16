package frametest

import "testing"

func TestBorderBreaks(t *testing.T) {
	whole := "╭──╮╭─╮\n│ab││c│\n├──┤╰─╯\n╰──╯ x \n"
	if b := BorderBreaks(whole); len(b) != 0 {
		t.Fatalf("an aligned screen breaks: %v", b)
	}
	shifted := "╭───╮\n│ x│\n╰───╯\n"
	if b := BorderBreaks(shifted); len(b) == 0 {
		t.Fatal("a border one column off passes")
	}
}
