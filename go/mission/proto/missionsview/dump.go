package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

func dump(proto string, width, height int, seq []string) {
	var mm tea.Model = model{proto: proto, width: width, high: height, proj: 0, edit: 7}
	for _, k := range seq {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		default:
			if strings.HasPrefix(k, "type:") {
				for _, r := range k[5:] {
					mm, _ = mm.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
				continue
			}
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		mm, _ = mm.Update(msg)
	}
	fmt.Print(mm.View().Content)
}
