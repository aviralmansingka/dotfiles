package holotable

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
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
	m := seeded(t, 160, 45, WithProjects(NewDemoProjects()))
	got := strings.Join(sideLabels(m), "|")
	if !strings.Contains(got, "Projects|") || !strings.Contains(got, "Missions|# bus-store|1 finished") {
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
	m := seeded(t, 160, 45, WithProjects(NewDemoProjects()))
	pickSide(t, m, "1 finished")
	press(m, "enter")
	pickSide(t, m, "# holotable-comms")
	press(m, " A")
	frame := strings.Join(plain(m), "\n")
	if m.archiving == nil || !strings.Contains(frame, "Archive #holotable-comms?") || !strings.Contains(frame, "mission succeeded") {
		t.Fatalf("no archive dialog:\n%s", frame)
	}
	press(m, "n")
	if m.archiving != nil || !strings.Contains(strings.Join(sideLabels(m), "|"), "# holotable-comms") {
		t.Fatalf("any other key keeps it: %q", sideLabels(m))
	}
	pickSide(t, m, "# holotable-comms")
	press(m, " A", "y")
	if got := strings.Join(sideLabels(m), "|"); strings.Contains(got, "holotable-comms") {
		t.Fatalf("archived channel still listed: %s", got)
	}
	press(m, " .")
	pickSide(t, m, "◌ holotable-comms")
	press(m, " A")
	if m.archiving != nil {
		t.Fatal("restoring asks for confirmation")
	}
	if got := strings.Join(sideLabels(m), "|"); !strings.Contains(got, "# holotable-comms") {
		t.Fatalf("restored channel missing: %s", got)
	}
	press(m, " .")
	if m.showArchived {
		t.Fatal(". did not hide archived channels again")
	}
}

func TestProjectsViewListsProjectsWithStatusAndArchives(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45, WithProjects(NewDemoProjects()))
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
	press(m, " A", "y")
	press(m, " .")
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
	m := seeded(t, 160, 45, WithProjects(NewDemoProjects()))
	pickSide(t, m, "Inbox")
	press(m, " A")
	if m.archiving != nil {
		t.Fatal("A on the Inbox row asked to archive")
	}
}

func projectsPage(t *testing.T, w int) *Model {
	t.Helper()
	m := seeded(t, w, 45, WithProjects(NewDemoProjects()))
	drain(m, m.goView(view{kind: entryProjects}))
	m.focus = PaneMain
	return m
}

func wantFrame(t *testing.T, m *Model, wants ...string) {
	t.Helper()
	frame := frameText(m)
	for _, want := range wants {
		if !strings.Contains(frame, want) {
			t.Fatalf("no %q in:\n%s", want, frame)
		}
	}
}

func TestNCreatesAProjectForARepo(t *testing.T) {
	t.Parallel()
	m := projectsPage(t, 160)
	press(m, "n")
	press(m, "enter")
	wantFrame(t, m, "New project", "give it a name")
	press(m, "Dotfiles", "enter")
	wantFrame(t, m, "a project named dotfiles already exists")
	press(m, "2", "enter")
	wantFrame(t, m, "dotfiles already takes those missions")
	press(m, "tab", "l", "enter")
	if m.projForm != nil {
		t.Fatalf("the form is still open:\n%s", frameText(m))
	}
	wantFrame(t, m, "added Dotfiles2", "◆ Dotfiles2", "every mission in sandbox")
	if r, _ := m.projRow(); r.name != "Dotfiles2" {
		t.Fatalf("the cursor is on %+v", r)
	}
}

func TestNCreatesAProjectForALabel(t *testing.T) {
	t.Parallel()
	src := NewDemoProjects()
	src.projects = src.projects[1:]
	m := seeded(t, 160, 45, WithProjects(src))
	drain(m, m.goView(view{kind: entryProjects}))
	m.focus = PaneMain
	press(m, "n", "Missions", "tab", "tab", "l", "enter")
	wantFrame(t, m, "give the label its missions carry", "→ project:missions (2)")
	press(m, "nope", "enter")
	if m.projForm == nil || len(src.projects) != 1 {
		t.Fatal("a label with no value made a project")
	}
	press(m, "backspace", "backspace", "backspace", "backspace")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	drain(m, cmd)
	wantFrame(t, m, "2 missions go here now, from dotfiles")
	press(m, "enter")
	wantFrame(t, m, "◆ Missions  missions labelled project:missions in dotfiles  2 live")
}

func TestEscLeavesTheProjectFormWithoutCreating(t *testing.T) {
	t.Parallel()
	m := projectsPage(t, 160)
	press(m, "n", "Xq", "esc")
	if m.projForm != nil || len(m.book.Projects) != 2 {
		t.Fatalf("form %v, projects %+v", m.projForm, m.book.Projects)
	}
}

func TestMarkedChannelsArchiveAndRestoreTogether(t *testing.T) {
	t.Parallel()
	m := projectsPage(t, 160)
	press(m, "x")
	wantFrame(t, m, "2 marked", "■ # bus-store", "■ # holotable-comms")
	press(m, " A")
	wantFrame(t, m, "Archive 2 channels?", "1 mission is not finished")
	press(m, "n")
	wantFrame(t, m, "2 channels kept", "2 marked")
	press(m, " A", "y")
	wantFrame(t, m, "archived 2 channels", "0 live · 2 archived")
	if len(m.projMarks) != 0 {
		t.Fatalf("marks left: %v", m.projMarks)
	}
	press(m, " .", "x", " A")
	wantFrame(t, m, "restored 2 channels", "2 live")
}

func TestAOnAProjectArchivesAllItsChannels(t *testing.T) {
	t.Parallel()
	m := projectsPage(t, 160)
	press(m, " A")
	wantFrame(t, m, "Archive 2 channels of Missions?")
	press(m, "y")
	wantFrame(t, m, "0 live · 2 archived")
	press(m, " ")
	if slices.ContainsFunc(m.actions.items, func(it sheetItem) bool { return it.key == "A" }) {
		t.Fatal("a project with only archived channels offers to archive")
	}
}

func TestXMarksFinishedMissionsAndEscClears(t *testing.T) {
	t.Parallel()
	m := projectsPage(t, 160)
	press(m, " F")
	if got := m.markedPaths(); len(got) != 1 || got[0] != "m/dotfiles/holotable-comms" {
		t.Fatalf("marked %v", got)
	}
	press(m, "esc")
	if len(m.markedPaths()) != 0 {
		t.Fatal("esc kept the marks")
	}
}

type failingArchiver struct {
	bus.Store
	fail string
}

func (f failingArchiver) ArchiveChannel(ctx context.Context, actor, path string, archived bool) error {
	if path == f.fail {
		return errors.New("bus is away")
	}
	return f.Store.(bus.Archiver).ArchiveChannel(ctx, actor, path, archived)
}

func TestABulkArchiveThatStopsKeepsTheRestMarked(t *testing.T) {
	t.Parallel()
	m := projectsPage(t, 160)
	m.store = failingArchiver{m.store, "m/dotfiles/holotable-comms"}
	press(m, "x", " A", "y")
	wantFrame(t, m, "archived 1 of 2, then: bus is away", "1 live · 1 archived", "■ # holotable-comms")
}

func TestImportFromLinear(t *testing.T) {
	t.Parallel()
	m := projectsPage(t, 160)
	press(m, " I")
	wantFrame(t, m, "Import from Linear", "SOC2 Type I", "LAB · In Progress · into sandbox", "nothing is written to Linear")
	press(m, "a")
	wantFrame(t, m, "import 2")
	press(m, "enter")
	wantFrame(t, m, "added SOC2 Type I, Billing invoices", "◆ Billing invoices  its Linear project, in sandbox")
	press(m, " I", "enter")
	wantFrame(t, m, "imported as SOC2 Type I", "is imported already")
	if n := len(m.book.Projects); n != 4 {
		t.Fatalf("%d projects", n)
	}
}

type noLinear struct{ *DemoProjects }

func (noLinear) TrackerProjects(context.Context) ([]mission.TrackerProject, error) {
	return nil, errors.New("linear: HTTP 401")
}

func TestImportShowsWhyLinearFailed(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45, WithProjects(noLinear{NewDemoProjects()}))
	drain(m, m.goView(view{kind: entryProjects}))
	m.focus = PaneMain
	press(m, " I")
	wantFrame(t, m, "linear: HTTP 401")
	press(m, "esc")
	if m.projImport != nil {
		t.Fatal("esc left the import open")
	}
}

func TestProjectScreensFitAPhone(t *testing.T) {
	t.Parallel()
	m := seeded(t, 60, 30, WithProjects(NewDemoProjects()))
	drain(m, m.goView(view{kind: entryProjects}))
	m.focus = PaneMain
	for _, script := range [][]string{{"n", "tab", "tab", "l", "tab"}, {" I", "a"}, {"x", " A"}} {
		press(m, script...)
		assertFrame(t, m, 60, 30)
		press(m, "esc")
	}
}
