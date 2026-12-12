package main

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ui/holotable"
)

func boardKeys(t *testing.T, s *App, keys string) {
	t.Helper()
	store, err := sqlitebus.OpenDefault(t.Context())
	must(t, err)
	defer store.Close()
	src, err := liveBoard(platform.Args{}, store)
	must(t, err)
	m := holotable.New(t.Context(), store, "tester", holotable.WithBoard(src), holotable.WithRunner(missionRunner{s.Repo.VaultPath()}))
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 34})
	for _, r := range "gb" + keys {
		key := tea.KeyPressMsg{Code: r}
		if r >= ' ' {
			key.Text = string(r)
		}
		_, cmd := m.Update(key)
		if cmd == nil {
			continue
		}
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				m.Update(c())
			}
		case nil:
		default:
			m.Update(msg)
		}
	}
	for _, line := range strings.Split(ansi.Strip(m.Render()), "\n") {
		if strings.Contains(line, "error:") {
			t.Fatal(line)
		}
		if _, command, ok := strings.Cut(line, "│ mission "); ok {
			t.Log("mission " + strings.Trim(command, " │"))
		}
	}
}

func TestBoardKeysCLI(t *testing.T) {
	fixture := func(t *testing.T) (*crew, *App, string) {
		t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
		return stepFixture(t, 2, true)
	}
	t.Run("v", func(t *testing.T) {
		_, s, h := fixture(t)
		a := stepClaim(t, s, h, "S01")
		stepCommit(t, a.Cwd, "checked.txt", "ready\n")
		stepCLI(t, s, stepActor, "complete", h, "S01", "--brief", testBrief(t, successBrief))
		boardKeys(t, s, "vnot yet\x1b")
		if st := load(t, s, h).State; st.Pending != "C01" || len(st.Decisions) != 0 {
			t.Fatal("cancel changed C01")
		}
		boardKeys(t, s, "vchecked the logs\r")
		st := load(t, s, h).State
		if st.Pending != "" || st.Checkpoints["C01"].Status != "accepted" || len(st.Decisions) != 1 || st.Decisions[0].Note != "checked the logs" {
			t.Fatalf("pending=%q decisions=%+v", st.Pending, st.Decisions)
		}
		t.Logf("C01 accepted: %s", st.Decisions[0].Note)
	})
	for _, tc := range []struct{ from, how, branch string }{
		{"current", mission.SortieReopenCurrent, "mission/" + crewSlug},
		{"scratch", mission.SortieReopenScratch, "mission/" + crewSlug + "-sortie-2"},
	} {
		t.Run("t/"+tc.from, func(t *testing.T) {
			c, s, h := fixture(t)
			failSortie(t, s, h)
			boardKeys(t, s, "t"+tc.from+"\r")
			st := load(t, s, h).State
			if st.Status != mission.StatusRunning || st.Sortie != 2 || st.Sorties[1].How != tc.how || st.Runtime.Branch != tc.branch {
				t.Fatalf("status=%s sorties=%+v", st.Status, st.Sorties)
			}
			c.waitCalls(t, "pi", 2)
			t.Logf("sortie %d: %s on %s", st.Sortie, st.Status, st.Runtime.Branch)
		})
	}
	t.Run("R", func(t *testing.T) {
		c, s, h := fixture(t)
		a := stepClaim(t, s, h, "S01")
		stepCLI(t, s, stepActor, "fail", h, "S01", "--brief", testBrief(t, failureBrief))
		boardKeys(t, s, "Rcheck again\r")
		st := load(t, s, h).State
		if st.Sortie != 1 || st.Steps["S01"].Attempts != 2 || latestRun(t, s, h).ID == a.ID {
			t.Fatalf("sortie=%d step=%+v", st.Sortie, st.Steps["S01"])
		}
		call := c.waitCalls(t, "pi", 2)[1]
		if !strings.Contains(fileText(t, call.Env["MISSION_BRIEF"]), "## What to do differently\n\ncheck again\n") {
			t.Fatal("new attempt lacks retry note")
		}
		t.Log("sortie 1, S01 attempt 2: check again")
	})
}
