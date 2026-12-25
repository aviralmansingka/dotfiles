package holotable

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type recordingEdits struct {
	*DemoMissions
	did []string
	err error
}

func (r *recordingEdits) AcceptEdit(ctx context.Context, handle string, id int64, actor string) error {
	r.did = append(r.did, "accept "+handle+" "+actor)
	if r.err != nil {
		return r.err
	}
	return r.DemoMissions.AcceptEdit(ctx, handle, id, actor)
}

func (r *recordingEdits) SendBackEdit(ctx context.Context, handle string, id int64, feedback, actor string) error {
	r.did = append(r.did, "send back "+handle+" "+feedback)
	return r.DemoMissions.SendBackEdit(ctx, handle, id, feedback, actor)
}

func (r *recordingEdits) AskEdit(ctx context.Context, handle, text, actor string) error {
	r.did = append(r.did, "ask "+handle+" "+text)
	return r.DemoMissions.AskEdit(ctx, handle, text, actor)
}

func editsModel(t *testing.T, w, h int, src MissionSource, handle string) *Model {
	t.Helper()
	m := missionsModel(t, w, h, src)
	m.msn.open = handle
	press(m, "e")
	return m
}

func seesAll(t *testing.T, m *Model, want ...string) {
	t.Helper()
	screen := strings.Join(strings.Fields(screenText(m)), " ")
	for _, w := range want {
		if !strings.Contains(screen, w) {
			t.Fatalf("the screen lacks %q:\n%s", w, screenText(m))
		}
	}
}

func TestEditsAreSentBackRevisedAndAccepted(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {50, 44}} {
		src := &recordingEdits{DemoMissions: NewDemoMissions(time.Now())}
		m := editsModel(t, size[0], size[1], src, "dotfiles/tracker-sync")
		assertFrame(t, m, size[0], size[1])
		seesAll(t, m, "edits ●1", "▸ edit #2 v1", "● pending", "@@ S04", "- The revert comment says why.", "+ The issue body is restored")
		press(m, "a", "r", "s", "h", "o", "r", "t", "e", "r", "enter")
		assertFrame(t, m, size[0], size[1])
		seesAll(t, m, "✗ sent back edit #2 v1", "shorter", "▸ edit #2 v2")
		press(m, "aa")
		seesAll(t, m, "edit #2 v2 accepted")
		if len(src.did) != 2 || src.did[0] != "send back dotfiles/tracker-sync shorter" || src.did[1] != "accept dotfiles/tracker-sync aviral" {
			t.Fatalf("did %q", src.did)
		}
		press(m, "aa")
		if len(src.did) != 2 {
			t.Fatalf("A decided an accepted edit again: %q", src.did)
		}
	}
}

func TestEditsAskCodyAndNeedANote(t *testing.T) {
	src := &recordingEdits{DemoMissions: NewDemoMissions(time.Now())}
	m := editsModel(t, 160, 45, src, "dotfiles/missions-view")
	seesAll(t, m, "No edits yet")
	press(m, "a", "e", "enter", "e", "x", "esc")
	if len(src.did) != 0 {
		t.Fatalf("did %q", src.did)
	}
	press(m, "e", "s", "p", "l", "i", "t", "enter")
	seesAll(t, m, "split", "asked Cody")
	if len(src.did) != 1 || src.did[0] != "ask dotfiles/missions-view split" {
		t.Fatalf("did %q", src.did)
	}
	press(m, "esc")
	seesAll(t, m, "RUNS ON")
}

func TestAnEditThatFailsStaysPending(t *testing.T) {
	src := &recordingEdits{DemoMissions: NewDemoMissions(time.Now()), err: errors.New("S04 is running")}
	m := editsModel(t, 160, 45, src, "dotfiles/tracker-sync")
	press(m, "aa")
	seesAll(t, m, "S04 is running", "● pending")
}

func TestOnlyTheGeneralDecidesAnEdit(t *testing.T) {
	src := &recordingEdits{DemoMissions: NewDemoMissions(time.Now())}
	m := editsModel(t, 160, 45, src, "dotfiles/tracker-sync")
	m.actor = "aviral/commander"
	press(m, "aa", "ar")
	if len(src.did) != 0 {
		t.Fatalf("the commander did %q", src.did)
	}
	seesAll(t, m, "only the general may")
}

func TestTheBoardSaysAnEditWaits(t *testing.T) {
	m := missionsModel(t, 160, 45, NewDemoMissions(time.Now()))
	seesAll(t, m, "● 1 edit to review")
}
