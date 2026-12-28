package holotable

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type commsMissions struct {
	MissionSource
	cards []MissionCard
}

func (s *commsMissions) List(context.Context) ([]MissionCard, error) { return s.cards, nil }

type commsCheckpoints struct{ accepted []string }

func (c *commsCheckpoints) Accept(handle, id, note, actor string) (string, error) {
	c.accepted = append(c.accepted, handle+" "+id+" "+note)
	return id + " accepted", nil
}

func (c *commsCheckpoints) SendBack(handle, id, note, actor string) (string, error) {
	return id + " sent back", nil
}

type commsWorld struct {
	store bus.Store
	src   *commsMissions
	gates *commsCheckpoints
	ask   int64
}

func (w *commsWorld) post(t *testing.T, in bus.PostInput) int64 {
	t.Helper()
	res, err := w.store.Post(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return res.Message.ID
}

const (
	cody    = "aviral/commander"
	captain = "aviral/captain-login"
)

func commsFixture(t *testing.T) *commsWorld {
	t.Helper()
	at := time.Now()
	step := func(id, title, status string, live bool) MissionStep {
		s := MissionStep{ID: id, Title: title, Status: status, Live: live}
		if live {
			s.Attempts = []MissionAttempt{{ID: id + "-1", Started: at.Add(-4 * time.Minute)}}
		}
		return s
	}
	w := &commsWorld{store: tempStore(t), gates: &commsCheckpoints{}, src: &commsMissions{MissionSource: NewDemoMissions(at), cards: []MissionCard{
		{Handle: "shop/login", Repo: "shop", Title: "Sign in with a code", Status: string(mission.StatusRunning), Lane: LaneRunning,
			Steps: []MissionStep{step("S01", "Send the code", "passed", false), step("S02", "Check the code", "", true), step("S03", "Remember the device", "", false)}},
		{Handle: "shop/search", Repo: "shop", Title: "Faster search", Status: string(mission.StatusWaiting), Lane: LaneCall,
			Steps: []MissionStep{step("S01", "Measure it", "passed", false), step("S02", "Index the names", "passed", false)},
			Gates: []MissionGate{{ID: "C01", After: "S02", Question: "Is the new search fast enough?", Status: "pending"}}},
		{Handle: "shop/emails", Repo: "shop", Title: "Receipts by email", Status: string(mission.StatusSucceeded), Lane: LaneDone, Steps: []MissionStep{step("S01", "Send them", "passed", false)}},
		{Handle: "docs/guide", Repo: "docs", Title: "A getting started guide", Status: string(mission.StatusReady), Lane: LaneReady},
	}}}
	chat := bus.CommanderChat("shop")
	w.post(t, bus.PostInput{Channel: chat, Author: "aviral", Text: "How are the two missions doing?"})
	w.post(t, bus.PostInput{Channel: chat, Author: cody, Text: "shop/login is on its second step, and shop/search waits for you."})
	w.post(t, bus.PostInput{Channel: "m/shop/login", Author: captain, Text: "The code goes out by email now."})
	w.ask = w.post(t, bus.PostInput{Channel: chat, Author: captain, Text: "How long should a code last?", Mentions: []string{"aviral"}, Reserved: true,
		Labels: map[string]string{"kind": "decision", "mission.handle": "shop/login", "step": "S02", bus.OptionLabel(1): "Ten minutes", bus.OptionLabel(2): "One hour"}})
	return w
}

func (w *commsWorld) open(t *testing.T, width, height int) *Model {
	t.Helper()
	m := open(t, w.store, "aviral", width, height, WithMissions(w.src), WithCheckpoints(w.gates), WithNotes(w.store.(bus.Memory)))
	press(m, "g", "C")
	m.focus = PaneMain
	m.Update(nil)
	return m
}

func wantOn(t *testing.T, m *Model, wants ...string) {
	t.Helper()
	screen := screenText(m)
	for _, want := range wants {
		if !strings.Contains(screen, want) {
			t.Fatalf("the screen lacks %q:\n%s", want, screen)
		}
	}
}

func (w *commsWorld) live(t *testing.T, m *Model) {
	t.Helper()
	head, err := w.store.Head(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, cmd := m.Update(liveMsg{head: head, rev: m.rev + 1})
	drain(m, cmd)
}

func tapOn(t *testing.T, m *Model, text string) {
	t.Helper()
	x, y := cellOf(t, m, text)
	touchDown(m, x, y)
	advance(m, 80*time.Millisecond)
	touchUp(m, x, y)
	advance(m, time.Second)
	mouse(m, gestureTickMsg{})
}

func TestCommsShowsTheProjectsMissionsAsCards(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 45}, {120, 40}, {80, 40}, {48, 60}, {40, 50}} {
		m := commsFixture(t).open(t, size[0], size[1])
		assertFrame(t, m, size[0], size[1])
		t.Log("\n" + screenText(m))
		wantOn(t, m, "shop · Cody", "1 running", "2 waiting on you", "Faster search", "Is the new search fast enough?", "How long should a code last?", "1 Ten minutes", "Message Cody")
		if strings.Contains(screenText(m), "kind=") {
			t.Fatal("the chat shows labels")
		}
	}
}

func TestCommsAnswersADecisionWithTwoTaps(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 45}, {48, 60}} {
		w := commsFixture(t)
		m := w.open(t, size[0], size[1])
		tapOn(t, m, "2 One hour")
		wantOn(t, m, "Answer 2. One hour")
		if m.mode != ModeNormal {
			t.Fatal("tapping an option starts writing")
		}
		tapOn(t, m, "Answer 2. One hour")
		w.live(t, m)
		wantOn(t, m, "✓ 2. One hour", "answered")
		replies, err := w.store.Read(context.Background(), bus.ReadFilter{Thread: w.ask})
		if err != nil || len(replies) != 2 || replies[1].Labels[bus.LabelPick] != "2" || replies[1].ReplyTo != w.ask {
			t.Fatalf("answer = %+v, %v", replies, err)
		}
	}
}

func TestCommsShowsAnAnswerGivenElsewhere(t *testing.T) {
	t.Parallel()
	w := commsFixture(t)
	m := w.open(t, 160, 45)
	w.post(t, bus.PostInput{Channel: bus.CommanderChat("shop"), Author: "aviral", Re: w.ask, ReplyTo: w.ask, Text: "1. Ten minutes", Labels: map[string]string{"kind": "answer", bus.LabelPick: "1"}, Reserved: true})
	w.live(t, m)
	wantOn(t, m, "✓ 1. Ten minutes", "1 waiting on you")
}

func TestCommsApprovesACheckpointWithoutTyping(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 45}, {48, 60}} {
		w := commsFixture(t)
		m := w.open(t, size[0], size[1])
		tapOn(t, m, "1 Approve")
		tapOn(t, m, "y Approve C01")
		if len(w.gates.accepted) != 1 || !strings.HasPrefix(w.gates.accepted[0], "shop/search C01") || m.mode != ModeNormal {
			t.Fatalf("accepted = %v in mode %v", w.gates.accepted, m.mode)
		}
	}
}

func TestCommsOpensAMissionBesideTheChat(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 45}, {48, 60}} {
		w := commsFixture(t)
		m := w.open(t, size[0], size[1])
		tapOn(t, m, "Faster search")
		if m.commsMission() != "shop/search" || m.mode != ModeNormal {
			t.Fatalf("a tap on the card opened %q in mode %v", m.commsMission(), m.mode)
		}
		assertFrame(t, m, size[0], size[1])
		press(m, "esc")
		drain(m, m.openCommsMission("shop/login"))
		assertFrame(t, m, size[0], size[1])
		t.Log("\n" + screenText(m))
		wantOn(t, m, "Check the code", "The code goes out by email now.", "Message the captain", "Ten minutes")
		press(m, "i", "use six digits", "enter")
		w.live(t, m)
		msgs, err := w.store.Read(context.Background(), bus.ReadFilter{Channel: "m/shop/login"})
		if err != nil || len(msgs) != 2 || msgs[1].Text != "use six digits" || msgs[1].Re != 0 {
			t.Fatalf("mission channel = %+v, %v", msgs, err)
		}
		wantOn(t, m, "use six digits")
		tapOn(t, m, "1 Ten minutes")
		wantOn(t, m, "Answer 1. Ten minutes")
	}
}

func TestCommsSidebarGroupsProjectsAndTheirMissions(t *testing.T) {
	t.Parallel()
	w := commsFixture(t)
	m := w.open(t, 160, 45)
	got := strings.Join(sideLabels(m), "|")
	want := "Comms|shop|Sign in with a code|Faster search|✓ 1 finished|docs"
	if !strings.Contains(got, want) {
		t.Fatalf("sidebar = %s, want %s", got, want)
	}
	if strings.Contains(got, "# comms/") {
		t.Fatalf("a commander's chat is listed as a channel: %s", got)
	}
	pickSide(t, m, "Faster search")
	press(m, "enter")
	if m.commsMission() != "shop/search" || m.focus != PaneThread {
		t.Fatalf("enter on a mission opened %q", m.commsMission())
	}
	pickSide(t, m, "Faster search")
	press(m, "j", "enter")
	if m.view.path != "comms/docs" || m.threadOpen {
		t.Fatalf("enter on docs opened %v with thread %v", m.view, m.threadOpen)
	}
	wantOn(t, m, "Ask Cody for anything in docs.")
	press(m, "g", "o")
	if m.commsMission() != "shop/search" {
		t.Fatalf("going back opened %q", m.commsMission())
	}
}

func TestCommsKeepsTheSelectionWhenACardArrives(t *testing.T) {
	t.Parallel()
	w := commsFixture(t)
	m := w.open(t, 160, 45)
	press(m, "gg")
	at := m.items[m.mainCur]
	w.post(t, bus.PostInput{Channel: bus.CommanderChat("shop"), Author: cody, Text: "shop/login sent its first code."})
	w.live(t, m)
	if now := m.items[m.mainCur]; now.msg.ID != at.msg.ID || now.card != at.card {
		t.Fatalf("the selection moved from %v to %v", at.msg.Text, now.msg.Text)
	}
	wantOn(t, m, "└")
}

func TestCommsMessageTextAnimatesIn(t *testing.T) {
	t.Parallel()
	w := commsFixture(t)
	m := w.open(t, 160, 45)
	m.motion.off = false
	const text = "The search now answers in forty milliseconds, down from nine hundred, and shop/search is ready."
	w.post(t, bus.PostInput{Channel: bus.CommanderChat("shop"), Author: cody, Text: text})
	w.live(t, m)
	if strings.Contains(screenText(m), "nine hundred") {
		t.Fatal("the whole message showed at once")
	}
	frames := 0
	for ; m.motion.moving(); frames++ {
		m.Update(frameMsg{})
		assertFrame(t, m, 160, 45)
		if frames > 3*frameRate {
			t.Fatal("the message never finishes")
		}
	}
	if frames < 10 {
		t.Fatalf("the message showed in %d frames", frames)
	}
	wantOn(t, m, "nine hundred", "Faster search")
	m.motion.still()
	w.post(t, bus.PostInput{Channel: bus.CommanderChat("shop"), Author: cody, Text: "Motion is off now."})
	w.live(t, m)
	wantOn(t, m, "Motion is off now.")
}

func TestCommsWritesOnlyFromItsComposer(t *testing.T) {
	t.Parallel()
	w := commsFixture(t)
	m := w.open(t, 48, 60)
	for _, text := range []string{"How are the two", "is on its second", "Sign in with a code"} {
		tapOn(t, m, text)
		if m.mode != ModeNormal {
			t.Fatalf("a tap on %q starts writing", text)
		}
		if m.threadOpen {
			mouse(m, tea.KeyPressMsg{Code: tea.KeyEscape})
		}
	}
	tapOn(t, m, "Message Cody")
	if m.mode != ModeInsert {
		t.Fatal("a tap on the writing box does not start writing")
	}
	press(m, "hello", "enter")
	w.live(t, m)
	wantOn(t, m, "hello")
}

func TestCommsShowsAReportedQuestionOnceAndAFailureAsFailed(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 60}, {48, 70}} {
		w := commsFixture(t)
		w.src.cards = append(w.src.cards, MissionCard{Handle: "shop/import", Repo: "shop", Title: "Import the orders", Status: string(mission.StatusFailed), Lane: LaneCall})
		w.post(t, bus.ReportPost(bus.Report{ID: 1, Project: "shop", Commander: cody, Events: []bus.ReportEvent{
			{ReportInput: bus.ReportInput{Event: bus.ReportFailed, Mission: "shop/import"}},
			{ReportInput: bus.ReportInput{Event: bus.ReportQuestion, Mission: "shop/login", Message: w.ask}},
		}}, "shop/import failed, and shop/login has a question."))
		m := w.open(t, size[0], size[1])
		assertFrame(t, m, size[0], size[1])
		wantOn(t, m, "1 failed", "✕ Import the orders", "└ ◆ Sign in with a code")
		if n := strings.Count(screenText(m), "1 Ten minutes"); n != 1 {
			t.Fatalf("the question shows %d times:\n%s", n, screenText(m))
		}
		tapOn(t, m, "2 One hour")
		tapOn(t, m, "Answer 2. One hour")
		w.live(t, m)
		wantOn(t, m, "✓ 2. One hour", "● Sign in with a code")
	}
}

func TestCommanderChatsQuoteTheReplyAnAnswerIsAbout(t *testing.T) {
	for _, chat := range []string{bus.CommanderChat("shop"), bus.CommanderChannel} {
		w := commsFixture(t)
		root := w.post(t, bus.PostInput{Channel: chat, Author: cody, Text: "The emails are sent."})
		under := w.post(t, bus.PostInput{Channel: chat, Re: root, Author: "aviral", Text: "to everyone?"})
		w.post(t, bus.PostInput{Channel: chat, ReplyTo: under, Author: cody, Text: "Yes, all 40 of them."})
		items := fetchItems(context.Background(), w.store, "aviral", view{entryChannel, chat}).items
		last := items[len(items)-1]
		m := New(context.Background(), w.store, "aviral")
		if got := ansi.Strip(m.quoteOf(last, 60)); !strings.Contains(got, "to everyone?") {
			t.Fatalf("%s quotes %q", chat, got)
		}
		drawn := ansi.Strip(strings.Join(m.message(last.msg, 60, look{chat: chat != bus.CommanderChannel, quote: m.quoteOf(last, 60)}), "\n"))
		if q, a := strings.Index(drawn, "to everyone?"), strings.Index(drawn, "Yes, all 40"); q < 0 || a < q {
			t.Fatalf("%s draws\n%s", chat, drawn)
		}
	}
}
