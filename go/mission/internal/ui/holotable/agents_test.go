package holotable

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

type opened struct {
	target AgentTarget
	acting string
}

type fakeAgents struct {
	calls  []opened
	result AgentResult
	err    error
}

func (f *fakeAgents) Open(t AgentTarget, acting string) (AgentResult, error) {
	f.calls = append(f.calls, opened{t, acting})
	return f.result, f.err
}

func missionChannel(t *testing.T, s bus.Store) {
	t.Helper()
	if err := s.CreateChannel(context.Background(), "m/sandbox/smoke", false, "aviral"); err != nil {
		t.Fatal(err)
	}
}

func TestOOpensTheAgentWhoWroteTheMessage(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	missionChannel(t, s)
	post(t, s, bus.PostInput{Channel: "m/sandbox/smoke", Author: "aviral/trooper-smoke-1", Reserved: true, Text: "S01 done: tests green"})
	fake := &fakeAgents{result: AgentResult{Flash: "trooper-smoke-1: revived"}}
	m := open(t, s, "aviral", 140, 40, WithAgents(fake))
	openChannel(m, "m/sandbox/smoke")
	press(m, " o")
	want := opened{AgentTarget{Author: "aviral/trooper-smoke-1"}, "aviral"}
	if len(fake.calls) != 1 || fake.calls[0] != want {
		t.Fatalf("o asks for the message's author: %+v", fake.calls)
	}
	if m.flash != "trooper-smoke-1: revived" {
		t.Fatalf("the result shows inline: %q", m.flash)
	}
	press(m, " ", "o")
	if len(fake.calls) != 2 || fake.calls[1] != want {
		t.Fatalf("space o asks for the message's author: %+v", fake.calls)
	}
	fake.err = errors.New("rex session.view failed: no server")
	press(m, " o")
	if m.flash != "✗ rex session.view failed: no server" {
		t.Fatalf("a failure shows its reason: %q", m.flash)
	}
}

func TestOOnAPostAboutAStepOpensThatStepsAgent(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	missionChannel(t, s)
	post(t, s, bus.PostInput{Channel: "m/sandbox/smoke", Author: "aviral", Reserved: true, Text: "S02 failed: lint",
		Labels: map[string]string{"mission.event": "step-failed", "mission.handle": "sandbox/smoke", "mission.step": "S02"}})
	fake := &fakeAgents{result: AgentResult{Flash: "trooper-smoke-2: maximized (from labels)"}}
	m := open(t, s, "aviral", 140, 40, WithAgents(fake))
	openChannel(m, "m/sandbox/smoke")
	press(m, " o")
	if len(fake.calls) != 1 || fake.calls[0].target != (AgentTarget{Handle: "sandbox/smoke", Step: "S02", FromMessage: true}) {
		t.Fatalf("a post about a step points at that step: %+v", fake.calls)
	}
}

func TestAPersonsMessageOffersNoAgent(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	missionChannel(t, s)
	post(t, s, bus.PostInput{Channel: "m/sandbox/smoke", Author: "aviral", Text: "why did S01 skip lint?", Attachments: []bus.AttachmentInput{{Name: "build.log", Data: []byte("log")}}})
	fake := &fakeAgents{}
	m := open(t, s, "aviral", 140, 40, WithAgents(fake))
	openChannel(m, "m/sandbox/smoke")
	press(m, "o")
	if len(fake.calls) != 0 || m.picking != nil {
		t.Fatalf("a person's message opens an agent or file: %+v", fake.calls)
	}
	if !strings.Contains(m.flash, "no agent") {
		t.Fatalf("the flash says there is no agent: %q", m.flash)
	}
	m.openMenu()
	if slices.ContainsFunc(m.actions.items, func(it sheetItem) bool { return it.key == "o" }) {
		t.Fatalf("a person's message offers the agent: %+v", m.actions.items)
	}
}

func TestOCopiesTheCommandItCannotRunHere(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	missionChannel(t, s)
	post(t, s, bus.PostInput{Channel: "m/sandbox/smoke", Author: "aviral/commander", Reserved: true, Text: "on it"})
	fake := &fakeAgents{result: AgentResult{Flash: "not in Rex · copied: mission open --actor commander", Copy: "mission open --actor commander"}}
	m := open(t, s, "aviral", 140, 40, WithAgents(fake))
	openChannel(m, "m/sandbox/smoke")
	press(m, " ")
	_, cmd := m.Update(keyMsgs("o")[0])
	msg := cmd()
	_, clip := m.Update(msg)
	if clip == nil || m.flash != "not in Rex · copied: mission open --actor commander" {
		t.Fatalf("the command is copied and the flash keeps saying so: %q", m.flash)
	}
}

func TestMissionStepOpensItsAgentWithOAndSpaceO(t *testing.T) {
	t.Parallel()
	fake := &fakeAgents{result: AgentResult{Flash: "trooper-tracker-sync-4: maximized"}}
	m := seeded(t, 140, 40, WithMissions(NewDemoMissions(time.Now())), WithMissionRepo("dotfiles"), WithAgents(fake))
	press(m, "gm", "l", "enter")
	want := opened{AgentTarget{Handle: "dotfiles/tracker-sync", Step: "S03"}, m.actor}
	press(m, "o")
	if len(fake.calls) != 1 || fake.calls[0] != want {
		t.Fatalf("o asks for the selected step's agent: %+v", fake.calls)
	}
	if m.flash != "trooper-tracker-sync-4: maximized" {
		t.Fatalf("the result shows inline: %q", m.flash)
	}
	press(m, " ", "o")
	if len(fake.calls) != 2 || fake.calls[1] != want {
		t.Fatalf("space o asks for the selected step's agent: %+v", fake.calls)
	}
}

func TestMissionStepWithoutAttemptsHasNoAgent(t *testing.T) {
	t.Parallel()
	fake := &fakeAgents{}
	m := seeded(t, 140, 40, WithMissions(NewDemoMissions(time.Now())), WithMissionRepo("dotfiles"), WithAgents(fake))
	press(m, "gm", "l", "enter", "j", "o")
	if len(fake.calls) != 0 {
		t.Fatalf("a step nobody has run opens an agent: %+v", fake.calls)
	}
	if !strings.Contains(m.flash, "has no agent yet") {
		t.Fatalf("the flash says the step has no agent: %q", m.flash)
	}
}

func TestTheMessageMenuOpensItsAgent(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	missionChannel(t, s)
	post(t, s, bus.PostInput{Channel: "m/sandbox/smoke", Author: "aviral/captain-smoke", Reserved: true, Text: "dispatching S03"})
	m := open(t, s, "aviral", 140, 40, WithAgents(&fakeAgents{}))
	openChannel(m, "m/sandbox/smoke")
	m.openMenu()
	labels := []string{}
	for _, it := range m.actions.items {
		labels = append(labels, it.label)
	}
	if !slices.ContainsFunc(m.actions.items, func(it sheetItem) bool { return it.key == "o" && it.label == "Open captain-smoke" }) {
		t.Fatalf("the phone's message sheet offers the agent on o: %v", labels)
	}
}

func TestOOpensTheAgentBehindAThreadMessage(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	missionChannel(t, s)
	root := post(t, s, bus.PostInput{Channel: "m/sandbox/smoke", Author: "aviral", Text: "root"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/trooper-smoke-1", Reserved: true, Text: "S01 done: tests green"})
	fake := &fakeAgents{result: AgentResult{Flash: "trooper-smoke-1: maximized"}}
	m := open(t, s, "aviral", 140, 40, WithAgents(fake))
	openChannel(m, "m/sandbox/smoke")
	press(m, "enter", "j")
	if m.screen() != screenThread {
		t.Fatalf("the thread did not open: %s", screenNames[m.screen()])
	}
	want := opened{AgentTarget{Author: "aviral/trooper-smoke-1"}, "aviral"}
	press(m, "o")
	if len(fake.calls) != 1 || fake.calls[0] != want {
		t.Fatalf("o asks for the thread message's author: %+v", fake.calls)
	}
	press(m, " ", "o")
	if len(fake.calls) != 2 || fake.calls[1] != want {
		t.Fatalf("space o asks for the thread message's author: %+v", fake.calls)
	}
}
