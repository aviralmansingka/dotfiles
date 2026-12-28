package holotable

import (
	"context"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type statusBook struct {
	*DemoProjects
	status map[string]string
}

func (b statusBook) Book(ctx context.Context) (ProjectBook, error) {
	book, err := b.DemoProjects.Book(ctx)
	book.Status = map[string]string{}
	for slug, s := range b.status {
		book.Status["m/sandbox/"+slug] = s
	}
	return book, err
}

func finishedSidebar(t *testing.T, w int, opts ...Option) *Model {
	t.Helper()
	ctx, s := context.Background(), tempStore(t)
	status := map[string]string{
		"canceled": string(mission.StatusCanceled), "failed": string(mission.StatusFailed), "running": string(mission.StatusRunning),
		"stopped": string(mission.StatusStopped), "succeeded": string(mission.StatusSucceeded),
	}
	for slug := range status {
		if _, err := s.Post(ctx, bus.PostInput{Channel: "m/sandbox/" + slug, Author: "commander", Text: "news from " + slug}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateChannel(ctx, "general", false, DemoUser); err != nil {
		t.Fatal(err)
	}
	return open(t, s, DemoUser, w, 45, append([]Option{WithProjects(statusBook{NewDemoProjects(), status})}, opts...)...)
}

func sandboxRows(m *Model) string {
	labels := sideLabels(m)
	labels = labels[slices.Index(labels, "Channels"):]
	return strings.Join(labels[slices.Index(labels, "sandbox"):], "|")
}

func wantSandbox(t *testing.T, m *Model, want string) {
	t.Helper()
	if got := sandboxRows(m); got != want {
		t.Fatalf("sidebar = %s, want %s", got, want)
	}
}

func TestCompletedMissionChannelsHideUnderOneRow(t *testing.T) {
	t.Parallel()
	const hidden = "sandbox|# failed|# running|# stopped|2 finished"
	m := finishedSidebar(t, 160)
	wantSandbox(t, m, hidden)
	pickSide(t, m, "2 finished")
	if r := m.side[m.sideCur]; r.unread != 2 {
		t.Fatalf("the row counts %d unread, want 2", r.unread)
	}
	wantFrame(t, m, "▸ 2 finished")
	press(m, "enter")
	wantSandbox(t, m, hidden+"|# canceled|# succeeded")
	if r := m.side[m.sideCur]; !r.finished || r.unread != 0 {
		t.Fatalf("cursor on %+v", r)
	}
	wantFrame(t, m, "▾ 2 finished")
	press(m, "enter")
	wantSandbox(t, m, hidden)
}

func TestFoldedSectionKeepsTheFinishedRowOnlyWhileUnread(t *testing.T) {
	t.Parallel()
	m := finishedSidebar(t, 160)
	m.toggleFold("m/sandbox")
	wantSandbox(t, m, "sandbox|# failed|# running|# stopped|2 finished")
	for i := range m.channels {
		m.channels[i].Unread = 0
	}
	m.rebuildSide()
	wantSandbox(t, m, "sandbox")
}

func TestOpenAndWatchedFinishedChannelsStayListed(t *testing.T) {
	t.Parallel()
	m := finishedSidebar(t, 160)
	drain(m, m.openView(view{kind: entryChannel, path: "m/sandbox/succeeded"}))
	wantSandbox(t, m, "sandbox|# failed|# running|# stopped|2 finished|# succeeded")
	drain(m, m.openView(view{kind: entryChannel, path: "general"}))
	m.watches = []bus.FollowTarget{{Channel: "m/sandbox/canceled"}}
	m.rebuildSide()
	wantSandbox(t, m, "sandbox|# failed|# running|# stopped|2 finished|# canceled")
}

func TestNextUnreadStillReachesAHiddenChannel(t *testing.T) {
	t.Parallel()
	m := finishedSidebar(t, 160)
	drain(m, m.openView(view{kind: entryChannel, path: "general"}))
	press(m, "]")
	if m.view.path != "m/sandbox/canceled" {
		t.Fatalf("opened %q", m.view.path)
	}
}

func TestAMissionThatFinishesLeavesTheSidebarLive(t *testing.T) {
	t.Parallel()
	m := finishedSidebar(t, 160)
	m.Update(missionsMsg{seq: m.msn.seq + 1, cards: []MissionCard{{Handle: "sandbox/running", Status: string(mission.StatusSucceeded)}}})
	wantSandbox(t, m, "sandbox|# failed|# stopped|3 finished")
	drain(m, m.loadBook())
	wantSandbox(t, m, "sandbox|# failed|# stopped|3 finished")
}

func TestTapOpensTheFinishedRowOnAPhone(t *testing.T) {
	t.Parallel()
	m := finishedSidebar(t, 48)
	press(m, "g", "c")
	wantFrame(t, m, "▸ 2 finished")
	clickOn(t, m, "2 finished")
	wantFrame(t, m, "▾ 2 finished", "# succeeded")
}
