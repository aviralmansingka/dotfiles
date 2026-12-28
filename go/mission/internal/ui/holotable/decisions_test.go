package holotable

import (
	"context"
	"maps"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

const decisionChannel = "m/dotfiles/holotable-decisions"

func askDecision(t *testing.T, s bus.Store, root int64, chain, step, text string, labels map[string]string) bus.Message {
	t.Helper()
	l := map[string]string{"kind": "decision", "step": step, "mission.handle": "dotfiles/holotable-decisions", "mission.decision": chain}
	maps.Copy(l, labels)
	return post(t, s, bus.PostInput{Channel: decisionChannel, Re: root, ReplyTo: root, Author: "aviral/captain-holotable-decisions", Text: text, Labels: l, Reserved: true})
}

func storageOptions() map[string]string {
	return map[string]string{
		bus.OptionLabel(1): "Labels on the post; flat k=v",
		bus.OptionLabel(2): "A JSON body on the post; one typed field",
		bus.OptionLabel(3): "A sidecar file",
		bus.LabelRecommend: "2",
	}
}

func decisionThread(t *testing.T) (bus.Store, bus.Message) {
	t.Helper()
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: decisionChannel, Author: "aviral/captain-holotable-decisions", Text: "S02 · Structured decisions", Labels: map[string]string{"step": "S02"}})
	post(t, s, bus.PostInput{Channel: decisionChannel, Re: root.ID, Author: "aviral/trooper-holotable-decisions-1", Text: "Options are text today."})
	return s, root
}

func answers(t *testing.T, s bus.Store) []bus.Message {
	t.Helper()
	got, err := s.Read(context.Background(), bus.ReadFilter{Labels: map[string]string{"kind": "answer"}, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestDecisionFloatSendsTheRecommendedOption(t *testing.T) {
	t.Parallel()
	s, root := decisionThread(t)
	q := askDecision(t, s, root.ID, "decision-1", "S02", "@aviral Where should a decision keep its options?\n- Labels on the post\n- A JSON body on the post\n- A sidecar file\nRecommendation: A JSON body on the post", storageOptions())
	m := open(t, s, "aviral", 140, 40)
	press(m, "gd")
	if m.decisions == nil {
		t.Fatal("g d opened no float")
	}
	frame := frameText(m)
	for _, want := range []string{"Decisions · 1 waiting", "dotfiles/holotable-decisions", "Where should a decision keep its options?",
		"1  Labels on the post", "2  A JSON body on the post", "★ recommended", "one typed field", "enter sends 2", "Question", "Context 2", "History 0"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the float lacks %q:\n%s", want, frame)
		}
	}
	press(m, "enter")
	got := answers(t, s)
	if len(got) != 1 {
		t.Fatalf("answers = %+v", got)
	}
	a := got[0]
	if a.Labels[bus.LabelPick] != "2" || a.Text != "2. A JSON body on the post" || a.Re != root.ID || a.ReplyTo != q.ID || a.Author != "aviral" {
		t.Fatalf("answer = %+v", a)
	}
	if m.decisions != nil || !strings.Contains(m.flash, "answered S02") {
		t.Fatalf("float stayed open or flash %q", m.flash)
	}
}

func TestDecisionFloatTogglesSeveralWithANote(t *testing.T) {
	t.Parallel()
	s, root := decisionThread(t)
	askDecision(t, s, root.ID, "decision-2", "S03", "@aviral Which checks gate the merge?", map[string]string{
		bus.OptionLabel(1): "go test ./...", bus.OptionLabel(2): "holo-drive tapes", bus.OptionLabel(3): "nix flake check", bus.LabelMulti: "true"})
	m := open(t, s, "aviral", 140, 40)
	press(m, "gd", "1", "3", " #")
	press(m, "Skip nix here")
	frame := frameText(m)
	for _, want := range []string{"[x] 1  go test", "[ ] 2  holo-drive", "[x] 3  nix flake", "❯ 1 3 # Skip nix here", "1,3 = go test ./..., nix flake check"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the float lacks %q:\n%s", want, frame)
		}
	}
	press(m, "enter")
	got := answers(t, s)
	if m.decisions != nil {
		t.Logf("note %q sending %v", m.decisions.note, m.decisions.sending)
	}
	if len(got) != 1 || got[0].Labels[bus.LabelPick] != "1,3" || got[0].Text != "1. go test ./...\n3. nix flake check\n\nSkip nix here" {
		t.Fatalf("answers = %+v", got)
	}
}

func TestDecisionFloatTakesProse(t *testing.T) {
	t.Parallel()
	s, root := decisionThread(t)
	askDecision(t, s, root.ID, "decision-3", "S02", "@aviral What should the empty view say?", nil)
	m := open(t, s, "aviral", 140, 40)
	press(m, "gd")
	if !m.decisions.typing {
		t.Fatal("a prose decision does not start at the prompt")
	}
	press(m, "Nothing waits on you.", "alt+enter", "Answered ones stay below.", "enter")
	got := answers(t, s)
	if len(got) != 1 || got[0].Labels[bus.LabelPick] != "" || got[0].Text != "Nothing waits on you.\nAnswered ones stay below." {
		t.Fatalf("answers = %+v", got)
	}
}

func TestDecisionFloatRefusesABadPick(t *testing.T) {
	t.Parallel()
	s, root := decisionThread(t)
	askDecision(t, s, root.ID, "decision-4", "S02", "@aviral Which one?", storageOptions())
	m := open(t, s, "aviral", 140, 40)
	press(m, "gd", "i", "1 2", "enter")
	if len(answers(t, s)) != 0 || !strings.Contains(frameText(m), "pick one option") {
		t.Fatalf("a second pick on a single-select was sent:\n%s", frameText(m))
	}
}

func TestDecisionFloatTabsShowContextAndHistory(t *testing.T) {
	t.Parallel()
	s, root := decisionThread(t)
	old := askDecision(t, s, root.ID, "decision-5", "S01", "@aviral Keep mission ask?", map[string]string{bus.OptionLabel(1): "Keep it", bus.OptionLabel(2): "Add mission decide"})
	post(t, s, bus.PostInput{Channel: decisionChannel, Re: root.ID, ReplyTo: old.ID, Author: "aviral", Text: "1. Keep it\n\nFewer verbs.", Reserved: true,
		Labels: map[string]string{"kind": "answer", bus.LabelPick: "1", "mission.decision": "decision-5", "mission.question": strconv.FormatInt(old.ID, 10)}})
	askDecision(t, s, root.ID, "decision-6", "S02", "@aviral Where do options live?", storageOptions())
	m := open(t, s, "aviral", 140, 40)
	press(m, "gd")
	frame := frameText(m)
	if !strings.Contains(frame, "Decisions · 1 waiting") || !strings.Contains(frame, "answered · 1 · space A show") || strings.Contains(frame, "Keep mission ask?") {
		t.Fatalf("the rail shows answered decisions before A:\n%s", frame)
	}
	press(m, " c")
	if frame = frameText(m); !strings.Contains(frame, "Fewer verbs.") || !strings.Contains(frame, "Options are text today.") {
		t.Fatalf("Context lacks the posts before it:\n%s", frame)
	}
	press(m, " H")
	if frame = frameText(m); !strings.Contains(frame, "❯ 1") || !strings.Contains(frame, "# Fewer verbs.") || !strings.Contains(frame, "1  Keep it") {
		t.Fatalf("History lacks the answered decision:\n%s", frame)
	}
	press(m, " A")
	if frame = frameText(m); !strings.Contains(frame, "Keep mission ask?") || !strings.Contains(frame, "answered shown") {
		t.Fatalf("A did not show answered decisions:\n%s", frame)
	}
}

func TestAAnswersTheOpenThreadsDecision(t *testing.T) {
	t.Parallel()
	s, root := decisionThread(t)
	q := askDecision(t, s, root.ID, "decision-7", "S02", "@aviral Where do options live?", storageOptions())
	m := open(t, s, "aviral", 140, 40)
	drain(m, m.goView(view{kind: entryChannel, path: decisionChannel}))
	press(m, "enter")
	if !m.threadOpen {
		t.Fatalf("enter did not open the thread")
	}
	if !strings.Contains(frameText(m), "Reply to the captain · a answers") {
		t.Fatalf("the reply composer does not point at the decision:\n%s", frameText(m))
	}
	press(m, "a")
	if m.decisions == nil {
		t.Fatal("a opened no float")
	}
	if d, ok := m.decisions.current(); !ok || d.q.ID != q.ID {
		t.Fatalf("a selected %+v, want #%d", d.q, q.ID)
	}
	press(m, "2", "enter")
	if frame := frameText(m); !strings.Contains(frame, "✓ decided") || strings.Contains(frame, "◆ decision") || strings.Contains(frame, "mission.option") {
		t.Fatalf("the thread does not show the decision as decided:\n%s", frame)
	}
}

func TestDecisionDrawerOnAPhone(t *testing.T) {
	t.Parallel()
	s, root := decisionThread(t)
	askDecision(t, s, root.ID, "decision-8", "S02", "@aviral Where do options live?", storageOptions())
	askDecision(t, s, root.ID, "decision-9", "S03", "@aviral Which gates?", map[string]string{bus.OptionLabel(1): "go test", bus.OptionLabel(2): "tapes", bus.LabelMulti: "true"})
	m := open(t, s, "aviral", 50, 30)
	press(m, "gd")
	rows := assertFrame(t, m, 50, 30)
	if !strings.Contains(rows[len(rows)-1], "╰") || !strings.Contains(strings.Join(rows, "\n"), "◆ Decisions · 2 waiting") {
		t.Fatalf("the drawer is not docked at the bottom:\n%s", strings.Join(rows, "\n"))
	}
	press(m, "l")
	if d, _ := m.decisions.current(); d.step != "S03" {
		t.Fatalf("l moved to %q, want S03", d.step)
	}
}

func TestParseDecisionAnswer(t *testing.T) {
	t.Parallel()
	single := decisionItem{opts: []bus.DecisionOption{{Label: "A"}, {Label: "B"}, {Label: "C"}}}
	multi := single
	multi.multi = true
	prose := decisionItem{}
	for _, c := range []struct {
		d    decisionItem
		in   string
		want string
		err  string
	}{
		{single, "2", "2. B", ""},
		{single, " 2 # because", "2. B\n\nbecause", ""},
		{single, "1 2", "", "pick one option"},
		{single, "4", "", "4 is not an option: 1-3"},
		{single, "# only a note", "", "pick an option: 1-3"},
		{single, "o neither, ship both", "Other: neither, ship both", ""},
		{multi, "3, 1", "1. A\n3. C", ""},
		{prose, "Free words # and a note", "Free words\n\nand a note", ""},
		{prose, "  ", "", "write an answer"},
	} {
		a, err := parseDecisionAnswer(c.d, c.in)
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Fatalf("%q: err %v, want %q", c.in, err, c.err)
			}
			continue
		}
		if err != nil || a.text(c.d) != c.want {
			t.Fatalf("%q: %q %v, want %q", c.in, a.text(c.d), err, c.want)
		}
	}
}
