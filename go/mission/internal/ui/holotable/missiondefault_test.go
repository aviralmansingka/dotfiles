package holotable

import (
	"strings"
	"testing"
	"time"
)

func withoutRunningModels(src *DemoMissions) *DemoMissions {
	for ci := range src.cards {
		for si := range src.cards[ci].Steps {
			s := &src.cards[ci].Steps[si]
			if !s.Live {
				continue
			}
			s.Model, s.Running = "", ""
			for ai := range s.Attempts {
				s.Attempts[ai].Model = ""
			}
		}
	}
	return src
}

func TestRunningStepWithoutModelReadsDefault(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {50, 45}} {
		m := missionsModel(t, size[0], size[1], withoutRunningModels(NewDemoMissions(time.Now())))
		assertFrame(t, m, size[0], size[1])
		board := screenText(m)
		if !strings.Contains(board, "S03") || !strings.Contains(strings.Join(strings.Fields(board), " "), "S03 default") {
			t.Fatalf("%v board lacks S03 default:\n%s", size, board)
		}
		if strings.Contains(board, "model not recorded") {
			t.Fatalf("%v board records a missing model:\n%s", size, board)
		}

		m.msn.open, m.msn.step = "dotfiles/tracker-sync", 2
		seesAll(t, m, "claude ·", "default now")
		if !strings.Contains(strings.Join(strings.Fields(screenText(m)), " "), "claude · default now") {
			t.Fatalf("%v inspector lacks default now:\n%s", size, screenText(m))
		}
	}
}

func TestRunningStepWithoutModelAttemptsReadDefault(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {50, 45}} {
		m := missionsModel(t, size[0], size[1], withoutRunningModels(NewDemoMissions(time.Now())))
		m.msn.open, m.msn.step = "dotfiles/tracker-sync", 2
		for range 20 {
			flat := strings.Join(strings.Fields(screenText(m)), " ")
			if strings.Contains(flat, "ATTEMPTS") {
				break
			}
			press(m, "space")
		}
		assertFrame(t, m, size[0], size[1])
		flat := strings.Join(strings.Fields(screenText(m)), " ")
		if !strings.Contains(flat, "ATTEMPTS") || !strings.Contains(flat, "#1 default ✗ failed") {
			t.Fatalf("%v attempts lack default:\n%s", size, screenText(m))
		}
		if !strings.Contains(flat, "#2 default ◉ running") {
			t.Fatalf("%v running attempt lacks default:\n%s", size, screenText(m))
		}
		if strings.Contains(flat, "model not recorded") {
			t.Fatalf("%v attempts record a missing model:\n%s", size, screenText(m))
		}
	}
}

func TestPickingModelOnRunningStepWithoutModelShowsDefaultNow(t *testing.T) {
	src := &recordingMissions{DemoMissions: withoutRunningModels(NewDemoMissions(time.Now()))}
	m := missionsModel(t, 160, 45, src)
	m.msn.models = map[string][]string{"claude": {"model-next"}}
	m.msn.open, m.msn.step = "dotfiles/tracker-sync", 2
	press(m, "m", "j", "enter")
	flat := strings.Join(strings.Fields(screenText(m)), " ")
	if !strings.Contains(flat, "default now ↻ model-next next") {
		t.Fatalf("the inspector lacks default now with the picked model:\n%s", screenText(m))
	}
	press(m, "esc")
	flat = strings.Join(strings.Fields(screenText(m)), " ")
	if !strings.Contains(flat, "S03 default ↻") {
		t.Fatalf("the board lacks default with the picked model:\n%s", screenText(m))
	}
}
