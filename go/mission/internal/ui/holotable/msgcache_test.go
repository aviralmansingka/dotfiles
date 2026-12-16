package holotable

import (
	"image/color"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestCachedMessagesMatchAFreshRender(t *testing.T) {
	m, _ := benchModel(t, 160, 45)
	steps := []func(*Model){
		func(m *Model) { press(m, "j", "j") },
		func(m *Model) { m.Update(tea.BackgroundColorMsg{Color: color.White}) },
		func(m *Model) { m.Update(tea.WindowSizeMsg{Width: 120, Height: 40}) },
		func(m *Model) { press(m, "tab", "j") },
		func(m *Model) { m.Update(tea.BackgroundColorMsg{Color: color.Black}) },
		func(m *Model) { press(m, "k") },
	}
	for i, step := range steps {
		step(m)
		got := m.Render()
		m.rendered = nil
		m.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
		if want := m.Render(); got != want {
			t.Fatalf("step %d: the cached frame differs from a fresh render:\n%s\nfresh:\n%s", i, got, want)
		}
	}
	if len(m.rendered) == 0 {
		t.Fatal("no message went through the cache")
	}
}
