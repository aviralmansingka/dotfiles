package holotable

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func drawRail(m *Model, steps []MissionStep) string {
	rail, w := stepRail(steps)
	var rows []string
	for i, s := range steps {
		if rail[i].join != "" {
			rows = append(rows, rail[i].join)
		}
		rows = append(rows, m.railCells(rail[i], w, "●")+" "+s.ID)
	}
	for i := range rows {
		rows[i] = strings.TrimRight(ansi.Strip(rows[i]), " ")
	}
	return "\n" + strings.Join(rows, "\n") + "\n"
}

func TestStepRail(t *testing.T) {
	step := func(id string, needs ...string) MissionStep {
		return MissionStep{ID: id, Needs: append([]string{}, needs...)}
	}
	for name, tc := range map[string]struct {
		steps []MissionStep
		want  string
	}{
		"a line": {[]MissionStep{{ID: "A"}, {ID: "B"}}, `
● A
● B
`},
		"no needs at all": {[]MissionStep{step("A"), step("B")}, `
● A
● B
`},
		"a diamond": {[]MissionStep{step("A"), step("B", "A"), step("C", "A"), step("D", "B", "C")}, `
●   A
├─╮
│ ● B
● │ C
├─╯
●   D
`},
		"three into one": {[]MissionStep{step("A"), step("B"), step("C"), step("D", "A", "B", "C")}, `
●     A
│ ●   B
│ │ ● C
├─┴─╯
●     D
`},
		"over an unrelated lane": {[]MissionStep{step("A"), step("B"), step("C"), step("D", "A", "C"), step("E", "B", "D")}, `
●     A
│ ●   B
│ │ ● C
├─│─╯
● │   D
├─╯
●     E
`},
	} {
		if got := drawRail(seeded(t, 160, 45), tc.steps); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, tc.want)
		}
	}
}

func TestMissionPageDrawsTheStepGraph(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {50, 45}} {
		m := missionsModel(t, size[0], size[1], NewDemoMissions(time.Now()))
		m.msn.open, m.msn.step = "dotfiles/rex-tabs", 5
		assertFrame(t, m, size[0], size[1])
		screen := screenText(m)
		for _, want := range []string{"├─╮", "│ ◉   S02 Reuse an open tab", "◉ │   S03 Name tabs", "├─╯", "◌     S06 Drive tape", "NEEDS", "◉ S03 Name tabs after their branch  running"} {
			if !strings.Contains(screen, want) {
				t.Errorf("%v: the page lacks %q:\n%s", size, want, screen)
			}
		}
	}
}

func TestACardListsEveryRunningStep(t *testing.T) {
	screen := screenText(missionsModel(t, 160, 45, NewDemoMissions(time.Now())))
	for _, want := range []string{"◉ S02 Reuse an open tab", "◉ S03 Name tabs after their branch", "claude-opus-5-5", "gpt-5-codex · quiet"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the board lacks %q:\n%s", want, screen)
		}
	}
}
