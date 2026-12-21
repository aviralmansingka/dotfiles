package holotable

import (
	"strings"
	"testing"
)

func sideLabels(m *Model) []string {
	var out []string
	for _, r := range m.side {
		out = append(out, r.label)
	}
	return out
}

func pickSide(t *testing.T, m *Model, label string) {
	t.Helper()
	for i, r := range m.side {
		if r.label == label {
			m.focus, m.sideCur = PaneSidebar, i
			return
		}
	}
	t.Fatalf("no sidebar row %q in %q", label, sideLabels(m))
}

func TestSidebarGroupsMissionChannelsByProject(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45, WithProjects(DemoProjects{}))
	got := strings.Join(sideLabels(m), "|")
	if !strings.Contains(got, "Projects|") || !strings.Contains(got, "Missions|# bus-store|# holotable-comms") {
		t.Fatalf("sidebar = %s", got)
	}
	for _, r := range m.side {
		if r.kind == entryGroup && r.label == "dotfiles" {
			t.Fatalf("a repo section is left once a project claims its channels: %s", got)
		}
	}
	if plainFrame := strings.Join(plain(m), "\n"); !strings.Contains(plainFrame, "▣ Projects") {
		t.Fatalf("no Projects row:\n%s", plainFrame)
	}
}

func TestArchiveHidesAChannelUntilDotShowsIt(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45, WithProjects(DemoProjects{}))
	pickSide(t, m, "# holotable-comms")
	press(m, "A")
	frame := strings.Join(plain(m), "\n")
	if m.archiving == nil || !strings.Contains(frame, "Archive #holotable-comms?") || !strings.Contains(frame, "mission succeeded") {
		t.Fatalf("no archive dialog:\n%s", frame)
	}
	press(m, "n")
	if m.archiving != nil || !strings.Contains(strings.Join(sideLabels(m), "|"), "# holotable-comms") {
		t.Fatalf("any other key keeps it: %q", sideLabels(m))
	}
	pickSide(t, m, "# holotable-comms")
	press(m, "A", "y")
	if got := strings.Join(sideLabels(m), "|"); strings.Contains(got, "holotable-comms") {
		t.Fatalf("archived channel still listed: %s", got)
	}
	press(m, ".")
	pickSide(t, m, "◌ holotable-comms")
	press(m, "A")
	if m.archiving != nil {
		t.Fatal("restoring asks for confirmation")
	}
	if got := strings.Join(sideLabels(m), "|"); !strings.Contains(got, "# holotable-comms") {
		t.Fatalf("restored channel missing: %s", got)
	}
	press(m, ".")
	if m.showArchived {
		t.Fatal(". did not hide archived channels again")
	}
}

func TestProjectsViewListsProjectsWithStatusAndArchives(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45, WithProjects(DemoProjects{}))
	drain(m, m.goView(view{kind: entryProjects}))
	frame := strings.Join(plain(m), "\n")
	for _, want := range []string{"▣ Projects", "2 projects · 2 live channels", "◆ Missions", "missions labelled project:missions in dotfiles",
		"● running", "✓ succeeded", "◆ dotfiles", "every mission in dotfiles  0 live"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("Projects view lacks %q:\n%s", want, frame)
		}
	}
	m.focus = PaneMain
	m.projCur = 2
	press(m, "A", "y")
	press(m, ".")
	frame = strings.Join(plain(m), "\n")
	if !strings.Contains(frame, "◌ holotable-comms") || !strings.Contains(frame, "1 live · 1 archived") {
		t.Fatalf("archived channel not shown with .:\n%s", frame)
	}
	m.projCur = 0
	press(m, "enter")
	if !m.folded[projectKey("Missions")] {
		t.Fatal("enter on a project does not fold it in the sidebar")
	}
}

func TestAOnTheInboxRowStillApproves(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45, WithProjects(DemoProjects{}))
	pickSide(t, m, "Inbox")
	press(m, "A")
	if m.archiving != nil {
		t.Fatal("A on the Inbox row asked to archive")
	}
}
