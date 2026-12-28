package holotable

import (
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

type fakeKeyboard struct {
	calls   []bool
	refuses bool
}

func (k *fakeKeyboard) Show(on bool) bool {
	k.calls = append(k.calls, on)
	return k.refuses
}

func (k *fakeKeyboard) take() []bool {
	got := k.calls
	k.calls = nil
	return got
}

func tapText(t *testing.T, m *Model, text string) {
	t.Helper()
	touch(t, m, tapSteps(cellOf(t, m, text))...)
	if m.width >= minWidth {
		assertFrame(t, m, m.width, m.rows)
	}
}

func TestKeyboardFollowsTypingOnAPhone(t *testing.T) {
	k := &fakeKeyboard{}
	m := seeded(t, 50, 30, WithKeyboard(k))
	want := func(step string, calls ...bool) {
		t.Helper()
		if got := k.take(); !slices.Equal(got, calls) {
			t.Fatalf("%s asked the keyboard %v, want %v:\n%s", step, got, calls, frameText(m))
		}
	}
	want("starting")
	tapText(t, m, "React")
	tapText(t, m, "thumbs up")
	tapText(t, m, "More")
	touch(t, m, tapSteps(1, 1)...)
	tapText(t, m, "≡")
	tapText(t, m, "Inbox")
	want("menus, a reaction and the drawer")
	tapText(t, m, "≡")
	tapText(t, m, "aviral")
	want("the list of profiles")
	touch(t, m, tapSteps(10, m.rows-2)...)
	want("its input", true)
	touch(t, m, tapSteps(1, 5)...)
	want("a tap outside", false)
	tapText(t, m, "⌕")
	want("find", true)
	touch(t, m, tapSteps(cellOf(t, m, "#commander"))...)
	want("picking a place", false)
	touch(t, m, tapSteps(10, m.rows-2)...)
	want("the composer", true)
	touch(t, m, tapSteps(10, m.rows-2)...)
	want("the composer again, in case the keyboard was put away", true)
	press(m, "hi")
	want("typing")
	touch(t, m, tapSteps(m.width-3, m.rows-2)...)
	want("send", false)
}

func TestKeyboardStaysPutOnADesktop(t *testing.T) {
	k := &fakeKeyboard{}
	m := seeded(t, 140, 40, WithKeyboard(k))
	press(m, "tab", "i", "hello", "esc", "/", "esc")
	if got := k.take(); len(got) != 0 {
		t.Fatalf("a wide terminal asked for the keyboard: %v", got)
	}
}

func TestFindByTap(t *testing.T) {
	m := seeded(t, 50, 30, WithProjects(NewDemoProjects()))
	tapText(t, m, "⌕")
	x, y := cellOf(t, m, "Inbox")
	touch(t, m, tapSteps(x, y)...)
	if m.mode != ModeNormal || m.view.kind != entryInbox {
		t.Fatalf("a tap on Inbox opened %s:\n%s", m.Location(), frameText(m))
	}
	tapText(t, m, "⌕")
	first := cellText(m, "Inbox")
	touch(t, m, swipeUp(10, 20, 9)...)
	if m.mode != ModeJump || m.jump.sel != 9 || !first || cellText(m, "│ Inbox") {
		t.Fatalf("a drag moved to row %d:\n%s", m.jump.sel, frameText(m))
	}
	touch(t, m, tapSteps(2, 6)...)
	if m.mode != ModeNormal {
		t.Fatal("a tap outside left the list open")
	}
}

func cellText(m *Model, text string) bool { return strings.Contains(frameText(m), text) }

func swipeUp(x, y, rows int) []touchStep {
	steps := []touchStep{{1e9, sgrDown(x, y)}}
	for i := 1; i <= rows; i++ {
		steps = append(steps, touchStep{4e7, sgrMove(x, y-i)})
	}
	return append(steps, touchStep{2e8, sgrUp(x, y-rows)})
}

func TestDeleteByTapAsksFirst(t *testing.T) {
	m, s, mine, _ := reviseFixture(t, 50, 30)
	ask := func() {
		selectRoot(t, m, mine.ID)
		tapText(t, m, "More")
		tapText(t, m, "D Delete")
		wantFrame(t, m, "Delete message", "Delete it", "Keep it")
	}
	gone := func() bool {
		got, err := s.Read(m.ctx, bus.ReadFilter{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(got, func(x bus.Message) bool { return x.ID == mine.ID && x.DeletedAt != nil }) ||
			!slices.ContainsFunc(got, func(x bus.Message) bool { return x.ID == mine.ID })
	}
	ask()
	touch(t, m, tapSteps(1, 1)...)
	press(m, "y")
	ask()
	tapText(t, m, "Keep it")
	if gone() {
		t.Fatal("the message went without a yes")
	}
	ask()
	tapText(t, m, "Delete it")
	if !gone() {
		t.Fatal("Delete it kept the message")
	}
}

func TestRunCommandsByTap(t *testing.T) {
	runner := &fakeRunner{dir: "/work/tree"}
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-runs", Text: agentCommands})
	m := open(t, s, "aviral", 50, 30, WithCommandRunner(runner))
	press(m, "e")
	wantFrame(t, m, "run 3", "A run all", "q close", "a all", "n none")
	tapText(t, m, "2  go")
	tapText(t, m, "3  git")
	tapText(t, m, "run 1")
	if m.runPick != nil || len(runner.runs) != 1 || !slices.Equal(runner.runs[0].Scripts, []string{"go build ./..."}) {
		t.Fatalf("ran %+v:\n%s", runner.runs, frameText(m))
	}
	press(m, "e")
	tapText(t, m, "A run all")
	tapText(t, m, "esc back out")
	if m.runPick == nil || m.runPick.confirm != nil || len(runner.runs) != 1 {
		t.Fatalf("back out:\n%s", frameText(m))
	}
	tapText(t, m, "4  mis")
	if m.runPick.input == nil || !m.typingText() {
		t.Fatal("a tap on a placeholder row did not edit it")
	}
	tapText(t, m, "esc cancel")
	touch(t, m, tapSteps(0, 0)...)
	if m.runPick != nil {
		t.Fatal("a tap outside left the commands open")
	}
	press(m, "e")
	tapText(t, m, "y yank")
	if !strings.HasPrefix(m.flash, "yanked go build") {
		t.Fatalf("yank: %q", m.flash)
	}
}

func TestDecisionsByTap(t *testing.T) {
	s, root := decisionThread(t)
	askDecision(t, s, root.ID, "decision-8", "S02", "@aviral Where do options live?", storageOptions())
	askDecision(t, s, root.ID, "decision-9", "S03", "@aviral Which gates?", map[string]string{bus.OptionLabel(1): "go test", bus.OptionLabel(2): "tapes", bus.LabelMulti: "true"})
	askDecision(t, s, root.ID, "decision-10", "S04", "@aviral What should it be called?", nil)
	m := open(t, s, "aviral", 50, 30)
	press(m, "gd")
	tapText(t, m, "Context")
	if m.decisions.tab != tabContext {
		t.Fatal("a tap on Context did not show it")
	}
	tapText(t, m, "Question")
	tapText(t, m, "l next")
	tapText(t, m, "go test")
	tapText(t, m, "tapes")
	tapText(t, m, "enter send")
	tapText(t, m, "A sidecar file")
	tapText(t, m, "Labels on the post")
	tapText(t, m, "enter send")
	got := answers(t, s)
	if len(got) != 2 || got[0].Labels[bus.LabelPick] != "1,2" && got[0].Labels[bus.LabelPick] != "1 2" || got[1].Labels[bus.LabelPick] != "1" {
		t.Fatalf("answers %+v:\n%s", got, frameText(m))
	}
	if m.decisions == nil || m.typingText() {
		t.Fatalf("an open question started typing by itself:\n%s", frameText(m))
	}
	tapText(t, m, "❯")
	if !m.typingText() {
		t.Fatal("a tap on the prompt did not start typing")
	}
	press(m, "Cody", "enter")
	if len(answers(t, s)) != 3 || m.decisions != nil {
		t.Fatalf("the typed answer was not sent:\n%s", frameText(m))
	}
}

func TestDecisionsMoveByStripAndSwipe(t *testing.T) {
	s, root := decisionThread(t)
	askDecision(t, s, root.ID, "decision-8", "S02", "Where?", storageOptions())
	askDecision(t, s, root.ID, "decision-9", "S03", "Which?", storageOptions())
	m := open(t, s, "aviral", 50, 30)
	press(m, "gd")
	step := func() string { d, _ := m.decisions.current(); return d.step }
	x, y := cellOf(t, m, "S03 Which")
	touch(t, m, tapSteps(x, y)...)
	if step() != "S03" {
		t.Fatalf("the strip opened %s", step())
	}
	touch(t, m, swipeSteps(10, 30, 20, 2e8)...)
	if step() != "S02" {
		t.Fatalf("a swipe right opened %s", step())
	}
}

func TestProjectsByTap(t *testing.T) {
	m := projectsPage(t, 50)
	tapText(t, m, "≡")
	touch(t, m, tapSteps(m.width-1, 20)...)
	press(m, "n")
	if !m.typingText() {
		t.Fatal("the name takes text")
	}
	tapText(t, m, "Repo")
	if m.projForm.repo != 1 || m.typingText() {
		t.Fatalf("a tap on Repo:\n%s", frameText(m))
	}
	tapText(t, m, "Takes")
	tapText(t, m, "Takes")
	tapText(t, m, "Name")
	press(m, "Field")
	touch(t, m, tapSteps(0, 0)...)
	if m.projForm == nil {
		t.Fatal("a tap outside threw the typed name away")
	}
	tapText(t, m, "enter create")
	wantFrame(t, m, "◆ Field")
	press(m, " I")
	tapText(t, m, "Billing")
	tapText(t, m, "import 1")
	if m.projImport != nil || !strings.Contains(m.flash, "Billing") || strings.Contains(m.flash, "SOC2") {
		t.Fatalf("import: %q\n%s", m.flash, frameText(m))
	}
	selected := slices.IndexFunc(m.projRows(), func(r projRow) bool { return r.path == "m/dotfiles/bus-store" })
	m.projCur = selected
	press(m, " A")
	if m.archiving == nil {
		t.Fatalf("row %d:\n%s", selected, frameText(m))
	}
	tapText(t, m, "any key")
	if m.archiving != nil || !strings.Contains(m.flash, "kept") {
		t.Fatalf("keep: %q\n%s", m.flash, frameText(m))
	}
	press(m, " A")
	tapText(t, m, "archive  ")
	if m.archiving != nil || strings.Contains(m.flash, "kept") {
		t.Fatalf("archive: %q\n%s", m.flash, frameText(m))
	}
}

func TestPromptsByTap(t *testing.T) {
	m := seeded(t, 50, 30)
	label := func() {
		tapText(t, m, "More")
		tapText(t, m, "L Label…")
		if m.mode != ModeLabel {
			t.Fatalf("Label… is mode %s", m.mode)
		}
	}
	label()
	touch(t, m, tapSteps(4, 8)...)
	if m.mode != ModeNormal {
		t.Fatal("a tap outside an empty prompt left it open")
	}
	label()
	press(m, "blocked")
	touch(t, m, tapSteps(4, 8)...)
	if m.mode != ModeLabel || !strings.Contains(m.flash, "tap again") {
		t.Fatalf("one tap outside dropped the typed label: %q", m.flash)
	}
	tapText(t, m, "➤")
	if msg, _ := m.selectedMsg(); m.mode != ModeNormal || msg.Labels["blocked"] == "" && !strings.Contains(frameText(m), "blocked") {
		t.Fatalf("➤ did not save the label %+v:\n%s", msg.Labels, frameText(m))
	}
}

func TestAThreadOnAPhoneShowsItsPrompt(t *testing.T) {
	m := seeded(t, 50, 30)
	tapText(t, m, "holotable shell")
	tapText(t, m, "More")
	tapText(t, m, "L Label…")
	wantFrame(t, m, "│ ╭─", "label ")
	press(m, strings.Repeat("x", 60)+"end")
	assertFrame(t, m, 50, 30)
	wantFrame(t, m, "xend")
	for range 63 {
		press(m, "backspace")
	}
	press(m, "blocked")
	tapText(t, m, "➤")
	if m.mode != ModeNormal || !m.threadOpen {
		t.Fatalf("mode %s, thread open %v", m.mode, m.threadOpen)
	}
	wantFrame(t, m, "blocked")
}

func TestCompletionByTap(t *testing.T) {
	m := seeded(t, 50, 30)
	touch(t, m, tapSteps(10, m.rows-2)...)
	press(m, "@")
	if m.comp == nil || len(m.comp.cands) < 2 {
		t.Fatalf("no completions:\n%s", frameText(m))
	}
	want := m.comp.cands[1].insert
	touch(t, m, tapSteps(cellOf(t, m, m.comp.cands[1].actor))...)
	if m.mode != ModeInsert || strings.TrimSpace(m.composer.Value()) != "@"+strings.TrimPrefix(want, "@") {
		t.Fatalf("a tap completed %q, want %q", m.composer.Value(), want)
	}
}

func TestHelpScrollsAndClosesByTouch(t *testing.T) {
	m := seeded(t, 50, 20)
	press(m, "?")
	touch(t, m, swipeUp(10, 15, 5)...)
	if !m.help || m.helpOff != 5 {
		t.Fatalf("a drag left the help at %d, open %v", m.helpOff, m.help)
	}
	touch(t, m, tapSteps(10, 10)...)
	if m.help {
		t.Fatal("a tap did not close the help")
	}
}

func TestHoldingAnEmptySpotOpensTheScreensMenu(t *testing.T) {
	m := open(t, tempStore(t), "aviral", 50, 30, WithProjects(NewDemoProjects()))
	drain(m, m.goView(view{kind: entryProjects}))
	m.focus = PaneMain
	touch(t, m, longPressSteps(20, 24)...)
	if m.actions == nil || !strings.Contains(frameText(m), "New project…") {
		t.Fatalf("no menu:\n%s", frameText(m))
	}
}

func TestARefusedKeyboardSaysWhatToTurnOnOnce(t *testing.T) {
	k := &fakeKeyboard{refuses: true}
	m := seeded(t, 50, 30, WithKeyboard(k))
	press(m, "i")
	if !strings.Contains(frameText(m), "turn on Remote Control in Rex's settings") {
		t.Fatalf("no word on why the keyboard stays:\n%s", frameText(m))
	}
	press(m, "esc")
	press(m, "i")
	if strings.Contains(frameText(m), "Remote Control") {
		t.Fatalf("the hint came back:\n%s", frameText(m))
	}
	k.refuses = false
	press(m, "esc")
	k.refuses = true
	press(m, "i")
	if !strings.Contains(frameText(m), "Remote Control") {
		t.Fatal("no hint after the setting was turned off again")
	}
}
