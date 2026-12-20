package bus

import (
	"fmt"
	"slices"
	"strings"
)

func MessageLine(m Message) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#%d %s", m.ID, m.Channel)
	if m.Re != 0 {
		fmt.Fprintf(&b, " re #%d", m.Re)
	}
	fmt.Fprintf(&b, " %s %s", m.CreatedAt.Local().Format("15:04:05"), m.Author)
	if len(m.Labels) > 0 {
		keys := make([]string, 0, len(m.Labels))
		for k := range m.Labels {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			if m.Labels[k] != "" {
				keys[i] = k + "=" + m.Labels[k]
			}
		}
		fmt.Fprintf(&b, " [%s]", strings.Join(keys, " "))
	}
	b.WriteString(": ")
	b.WriteString(strings.ReplaceAll(strings.TrimRight(m.Text, "\n"), "\n", "\n    "))
	b.WriteString("\n")
	return b.String()
}
