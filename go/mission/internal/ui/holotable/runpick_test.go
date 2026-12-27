package holotable

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

type fakeRunner struct {
	dir  string
	err  error
	runs []RunRequest
}

func (f *fakeRunner) Workdir(bus.Message) (string, error) { return f.dir, f.err }

func (f *fakeRunner) Run(req RunRequest) (string, error) {
	f.runs = append(f.runs, req)
	return "run #" + strings.TrimSpace(req.Channel) + " opened", nil
}

const agentCommands = "Before you merge, run these:\n\n" +
	"```bash\ngo build ./...\n```\n" +
	"```bash\ngo test ./...\n```\n" +
	"```bash\ngit push --force-with-lease\n```\n" +
	"```bash\nmission open <handle>\n```\n" +
	"```\nmake lint\n```\n"

func runPicker(t *testing.T, author, text string, opts ...Option) (*Model, bus.Message) {
	t.Helper()
	s := tempStore(t)
	msg := post(t, s, bus.PostInput{Channel: "general", Author: author, Text: text})
	m := open(t, s, "aviral", 140, 40, opts...)
	press(m, "G")
	if got, _ := m.selectedMsg(); got.ID != msg.ID {
		t.Fatalf("selected #%d, want #%d", got.ID, msg.ID)
	}
	return m, msg
}

func TestRunPickerChecksWhatCanRun(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{dir: "/work/tree"}
	m, msg := runPicker(t, "aviral/captain-runs", agentCommands, WithCommandRunner(runner))
	press(m, " e")
	if m.runPick == nil {
		t.Fatalf("e opened no picker: %q", m.flash)
	}
	frame := strings.Join(assertFrame(t, m, 140, 40), "\n")
	for _, want := range []string{"Run commands", "aviral/captain-runs (agent)", "runs in /work/tree",
		"[x] 1  go build ./...", "[x] 3  git push --force-with-lease", "⚠ rewrites remote history",
		"[ ] 4  mission open <handle>", "⚠ placeholder <handle> · i edits", "[ ] 5  make lint", "? untagged fence", "enter run 3"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the picker lacks %q:\n%s", want, frame)
		}
	}
	press(m, "j", "space", "enter")
	if m.runPick != nil || len(runner.runs) != 1 {
		t.Fatalf("enter did not run: %d runs", len(runner.runs))
	}
	want := RunRequest{Message: msg.ID, Thread: msg.ID, Channel: "general", Author: "aviral/captain-runs", Cwd: "/work/tree",
		Scripts: []string{"go build ./...", "git push --force-with-lease"}}
	if !reflect.DeepEqual(runner.runs[0], want) {
		t.Fatalf("ran %+v\nwant %+v", runner.runs[0], want)
	}
	if m.flash != "run #general opened" {
		t.Fatalf("flash %q", m.flash)
	}
}

func TestRunAllAsksOnceForAnAgentsFlaggedCommand(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{}
	m, _ := runPicker(t, "aviral/captain-runs", agentCommands, WithCommandRunner(runner))
	press(m, " e", "A")
	if m.runPick == nil || m.runPick.confirm == nil {
		t.Fatal("A on an agent's flagged command did not ask")
	}
	if frame := strings.Join(plain(m), "\n"); !strings.Contains(frame, "A runs 1 flagged from an agent: git push --force-with-lease") {
		t.Fatalf("the prompt does not name the flagged command:\n%s", frame)
	}
	press(m, "n")
	if len(runner.runs) != 0 || m.runPick == nil || m.runPick.confirm != nil {
		t.Fatalf("a key other than y must back out, not run: %d runs", len(runner.runs))
	}
	press(m, "A", "y")
	if len(runner.runs) != 1 {
		t.Fatal("A then y did not run")
	}
	if got, want := runner.runs[0].Scripts, []string{"go build ./...", "go test ./...", "git push --force-with-lease"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("A ran %q, want %q: no placeholder, no untagged fence", got, want)
	}
}

func TestRunAllNeedsNoPromptWithoutAFlag(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{}
	m, _ := runPicker(t, "aviral/captain-runs", "```bash\nmake\n```\n```bash\nmake test\n```", WithCommandRunner(runner))
	press(m, " e", "A")
	if len(runner.runs) != 1 || !reflect.DeepEqual(runner.runs[0].Scripts, []string{"make", "make test"}) {
		t.Fatalf("A ran %+v", runner.runs)
	}
}

func TestRunPickerEditsAPlaceholderAndTheCwd(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{dir: "/work/tree"}
	m, _ := runPicker(t, "aviral/captain-runs", "```bash\nmission open <handle>\n```\n```bash\nls\n```", WithCommandRunner(runner))
	press(m, " e", "space")
	if m.runPick.rows[0].checked || !strings.Contains(m.runPick.note, "edit <handle> first") {
		t.Fatalf("space checked a placeholder row: %q", m.runPick.note)
	}
	press(m, "i")
	if m.runPick.input == nil || m.runPick.input.Value() != "mission open <handle>" {
		t.Fatal("i did not open the row in the editor")
	}
	press(m, "ctrl+w", "dotfiles/run-commands", "enter")
	if r := m.runPick.rows[0]; r.script != "mission open dotfiles/run-commands" || !r.checked || r.placeholder != "" {
		t.Fatalf("after the edit: %+v", r)
	}
	press(m, "c", "ctrl+u", "/tmp/elsewhere", "enter", "enter")
	if len(runner.runs) != 1 || runner.runs[0].Cwd != "/tmp/elsewhere" ||
		!reflect.DeepEqual(runner.runs[0].Scripts, []string{"mission open dotfiles/run-commands", "ls"}) {
		t.Fatalf("ran %+v", runner.runs)
	}
}

func TestOwnSingleCommandRunsAtOnce(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{}
	m, _ := runPicker(t, "aviral", "```sh\nuname -a\n```", WithCommandRunner(runner))
	press(m, " e")
	if m.runPick != nil || len(runner.runs) != 1 || runner.runs[0].Scripts[0] != "uname -a" {
		t.Fatalf("e on your own one command: picker %v, runs %+v", m.runPick != nil, runner.runs)
	}
}

func TestRunPickerWithoutRexYanks(t *testing.T) {
	t.Parallel()
	m, _ := runPicker(t, "aviral/captain-runs", agentCommands)
	press(m, " e", "enter")
	if m.runPick == nil || !strings.Contains(screenText(m), "runs need Rex; y copies them instead") {
		t.Fatalf("enter without a runner:\n%s", screenText(m))
	}
	press(m, "y")
	if m.runPick != nil || m.flash != "yanked go build ./...\ngo test ./...\ngit push --force-with-lease" {
		t.Fatalf("y: %q", m.flash)
	}
}

func TestRunKeyOnAMessageWithoutCommands(t *testing.T) {
	t.Parallel()
	m, _ := runPicker(t, "bo", "nothing to run, only `inline` code")
	press(m, " e")
	if m.runPick != nil || slices.ContainsFunc(m.actions.items, func(it sheetItem) bool { return it.key == "e" }) {
		t.Fatal("a message without commands offers to run them")
	}
	press(m, "esc")
}

func TestRunPickerSwallowsMessageKeys(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-runs", Text: "```bash\nmake\n```"})
	m := open(t, s, "aviral", 140, 40)
	press(m, "G", " e", "d", "D", "esc")
	if m.runPick != nil || m.confirmDel != 0 {
		t.Fatal("keys under the picker reached the message")
	}
}

func TestRunPickerFitsAPhone(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-runs", Text: agentCommands})
	m := open(t, s, "aviral", 44, 22, WithCommandRunner(&fakeRunner{}))
	press(m, "G", " e")
	if m.runPick == nil {
		t.Fatalf("e on a phone: %q", m.flash)
	}
	frame := strings.Join(assertFrame(t, m, 44, 22), "\n")
	for _, want := range []string{"Run commands", "go build", "enter run 3 · space toggle · q close"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the picker lacks %q on a phone:\n%s", want, frame)
		}
	}
}

func TestRunKeyOpensThePickerInAChannelAndAThread(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{44, 22}, {140, 40}} {
		s := tempStore(t)
		root := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-runs", Text: "```bash\nmake root\n```"})
		post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-runs", Text: "```bash\nmake reply\n```", Re: root.ID})
		runner := &fakeRunner{}
		m := open(t, s, "aviral", size[0], size[1], WithCommandRunner(runner))
		press(m, "G", "e")
		if m.screen() != screenChannel || m.runPick == nil || m.runPick.msg.ID != root.ID {
			t.Fatalf("%v: e in the channel opened %+v", size, m.runPick)
		}
		press(m, "q")
		if m.runPick != nil {
			t.Fatalf("%v: q does not close the picker", size)
		}
		press(m, "enter", "j", "e", "enter")
		if m.screen() != screenThread || len(runner.runs) != 1 || runner.runs[0].Scripts[0] != "make reply" {
			t.Fatalf("%v: e in the thread ran %+v", size, runner.runs)
		}
	}
}

func TestRunKeySaysWhenThereIsNothingToRun(t *testing.T) {
	t.Parallel()
	m, _ := runPicker(t, "bo", "nothing to run, only `inline` code")
	press(m, "e")
	if m.runPick != nil || m.flash != "no shell commands in this message" {
		t.Fatalf("e without commands: picker %v, %q", m.runPick != nil, m.flash)
	}
}

func TestAPhoneThreadShowsWhatTheRunKeySays(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "bo", Text: "nothing to run"})
	m := open(t, s, "aviral", 44, 22)
	press(m, "G", "enter", "e")
	assertFrame(t, m, 44, 22)
	if m.screen() != screenThread || !strings.Contains(screenText(m), "no shell commands in this message") {
		t.Fatalf("e in a phone thread says nothing:\n%s", screenText(m))
	}
	press(m, "j")
	if !strings.Contains(screenText(m), "‹ #general") {
		t.Fatalf("the thread's title does not come back:\n%s", screenText(m))
	}
}

func TestOwnRiskyCommandAsksFirst(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{}
	m, _ := runPicker(t, "aviral", "```sh\nrm -rf build\n```", WithCommandRunner(runner))
	press(m, "e")
	if m.runPick == nil || len(runner.runs) != 0 {
		t.Fatalf("e on your own risky command: picker %v, runs %+v", m.runPick != nil, runner.runs)
	}
}

func TestRunPickerSaysWhyItRunsHere(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{err: errors.New("dotfiles/x runs on ec2-a; this is laptop, so commands run here")}
	m, _ := runPicker(t, "aviral/captain-runs", "```bash\nmake\n```", WithCommandRunner(runner))
	press(m, " e")
	here, _ := os.Getwd()
	if m.runPick == nil || m.runPick.cwd != here {
		t.Fatalf("the picker should fall back to holotable's directory %q", here)
	}
	if frame := strings.Join(plain(m), "\n"); !strings.Contains(frame, "runs on ec2-a; this is laptop") {
		t.Fatalf("the picker hides why:\n%s", frame)
	}
}
