package holotable

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

func typersRow(t *testing.T, m *Model, ts ...bus.Typer) {
	t.Helper()
	_, cmd := m.Update(typersMsg{typers: ts})
	drain(m, cmd)
}

func typer(actor, channel string, thread int64, until time.Time) bus.Typer {
	return bus.Typer{Actor: actor, Channel: channel, Thread: thread, Until: until}
}

func TestTypingPhoneNamesWrapAboveActionBar(t *testing.T) {
	for _, size := range [][2]int{{40, 20}, {50, 30}} {
		w, h := size[0], size[1]
		m, _, _, _ := reviseFixture(t, w, h)
		at := time.Now()
		pinNow(t, at)
		for _, name := range []string{"cody"} {
			typersRow(t, m,
				typer(name, "general", 0, at.Add(time.Hour)),
				typer("ana", "general", 0, at.Add(time.Hour)),
			)
			frame := assertFrame(t, m, w, h)
			bar := rowWith(t, frame, "Reply")
			if !strings.Contains(frame[bar-m.buttonRows()/2-1], typingStill+" "+name) || strings.Contains(frame[bar-m.buttonRows()/2-1], "ana") {
				t.Fatalf("%dx%d: the one agent row is not right above the bar:\n%s", w, h, strings.Join(frame, "\n"))
			}
			if !strings.HasPrefix(frame[bar+m.buttonRows()/2+1], " ╭") {
				t.Fatalf("%dx%d: the composer is not under the bar:\n%s", w, h, strings.Join(frame, "\n"))
			}
		}

		three := []string{"cody", "rex", "fives"}
		var ts []bus.Typer
		for _, name := range three {
			ts = append(ts, typer(name, "general", 0, at.Add(time.Hour)))
		}
		typersRow(t, m, ts...)
		frame := assertFrame(t, m, w, h)
		bar := rowWith(t, frame, "Reply")
		last := frame[bar-m.buttonRows()/2-1]
		if !strings.Contains(last, typingStill) {
			t.Fatalf("%dx%d: no spinner above the bar: %q", w, h, last)
		}
		for _, name := range three {
			if !strings.Contains(strings.Join(frame, "\n"), name) {
				t.Fatalf("%dx%d: three-name row hides %q:\n%s", w, h, name, strings.Join(frame, "\n"))
			}
		}
		if !strings.Contains(last, "cody") || !strings.Contains(last, "rex") || !strings.Contains(last, "fives") {
			t.Fatalf("%dx%d: three names do not fit one line: %q", w, h, last)
		}

		many := []string{"cody", "rex", "fives", "echo", "kilo", "mike", "oscar", "sierra", "tango", "victor"}
		ts = ts[:0]
		for _, name := range many {
			ts = append(ts, typer(name, "general", 0, at.Add(time.Hour)))
		}
		typersRow(t, m, ts...)
		frame = assertFrame(t, m, w, h)
		bar = rowWith(t, frame, "Reply")
		for _, label := range []string{"Reply", "React", "More"} {
			if !strings.Contains(frame[bar], label) {
				t.Fatalf("%dx%d: the wrapped names hid %q:\n%s", w, h, label, strings.Join(frame, "\n"))
			}
		}
		rows := frame[:bar]
		wrapped := 0
		found := map[string]bool{}
		for _, row := range rows {
			hit := false
			for _, name := range many {
				if strings.Contains(row, name) {
					hit = true
					found[name] = true
				}
			}
			if hit {
				wrapped++
			}
		}
		if wrapped < 2 {
			t.Fatalf("%dx%d: a long list did not wrap: %d rows\n%s", w, h, wrapped, strings.Join(frame, "\n"))
		}
		for _, name := range many {
			if !found[name] {
				t.Fatalf("%dx%d: wrapped list hides %q:\n%s", w, h, name, strings.Join(frame, "\n"))
			}
		}
		if !strings.Contains(frame[bar-m.buttonRows()/2-1], "victor") {
			t.Fatalf("%dx%d: the last wrapped line is not directly above the bar: %q", w, h, frame[bar-1])
		}
		if !strings.HasPrefix(frame[bar+m.buttonRows()/2+1], " ╭") {
			t.Fatalf("%dx%d: wrapped names pushed the composer away:\n%s", w, h, strings.Join(frame, "\n"))
		}
	}
}

func TestTypingSpinnerAnimatesWithoutInput(t *testing.T) {
	at := time.Now()
	m, _, _, _ := reviseFixture(t, 40, 20)
	pinNow(t, at)
	m.motion.off = false
	var ticks int
	var pending func(time.Time) tea.Msg
	m.tick = func(d time.Duration, f func(time.Time) tea.Msg) tea.Cmd {
		if d != typingSpinEvery {
			return nil
		}
		ticks++
		pending = f
		return func() tea.Msg { return f(time.Time{}) }
	}
	_, _ = m.Update(typersMsg{typers: []bus.Typer{typer("cody", "general", 0, at.Add(time.Hour))}})
	if ticks == 0 || pending == nil {
		t.Fatal("the visible indicator scheduled no spinner tick")
	}
	for i, want := range typingFrames[:4] {
		if got := m.typingGlyph(); got != want {
			t.Fatalf("frame %d is %q, want %q", i, got, want)
		}
		if frame := strings.Join(assertFrame(t, m, 40, 20), "\n"); !strings.Contains(frame, want+" cody") {
			t.Fatalf("frame %d does not show %q with cody:\n%s", i, want, frame)
		}
		msg := pending(time.Time{})
		if _, cmd := m.Update(msg); cmd == nil {
			t.Fatal("the spinner did not schedule its next frame")
		}
	}
	if ticks < 4 {
		t.Fatalf("the spinner scheduled %d ticks without input, want at least 4", ticks)
	}
	_, _ = m.Update(typersMsg{typers: nil})
	before := ticks
	_, _ = m.Update(typingSpinMsg{})
	if ticks != before {
		t.Fatal("the spinner kept ticking after the final name left")
	}
	if frame := strings.Join(assertFrame(t, m, 40, 20), "\n"); strings.Contains(frame, "cody") || strings.Contains(frame, typingFrames[0]) || strings.Contains(frame, typingStill) {
		t.Fatalf("the indicator stayed after the final name left:\n%s", frame)
	}
}

func TestTypingSpinnerReducedMotion(t *testing.T) {
	at := time.Now()
	m, _, _, _ := reviseFixture(t, 50, 30)
	pinNow(t, at)
	m.motion.still()
	var ticks int
	m.tick = func(d time.Duration, _ func(time.Time) tea.Msg) tea.Cmd {
		if d == typingSpinEvery {
			ticks++
		}
		return nil
	}
	typersRow(t, m, typer("cody", "general", 0, at.Add(time.Hour)))
	if ticks != 0 {
		t.Fatalf("reduced motion scheduled %d spinner ticks", ticks)
	}
	first := strings.Join(assertFrame(t, m, 50, 30), "\n")
	if !strings.Contains(first, typingStill+" cody") {
		t.Fatalf("no static symbol with reduced motion:\n%s", first)
	}
	for range 3 {
		_, _ = m.Update(typingSpinMsg{})
		if got := strings.Join(assertFrame(t, m, 50, 30), "\n"); got != first {
			t.Fatalf("the indicator moved with reduced motion:\n%s", got)
		}
		if ticks != 0 {
			t.Fatalf("reduced motion scheduled %d spinner ticks", ticks)
		}
	}
}

func TestTypingIndependentRemoval(t *testing.T) {
	at := time.Now()
	m, s, _, _ := reviseFixture(t, 50, 30)
	pinNow(t, at)
	ctx := context.Background()
	if err := s.Typing(ctx, "zoe", "general", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Typing(ctx, "yan", "general", 0); err != nil {
		t.Fatal(err)
	}
	follow(t, m)
	frame := strings.Join(assertFrame(t, m, 50, 30), "\n")
	if !strings.Contains(frame, typingStill+" yan, zoe") {
		t.Fatalf("both names are not shown:\n%s", frame)
	}
	if _, err := s.Post(ctx, bus.PostInput{Channel: "general", Author: "zoe", Text: "posted"}); err != nil {
		t.Fatal(err)
	}
	follow(t, m)
	frame = strings.Join(assertFrame(t, m, 50, 30), "\n")
	if strings.Contains(frame, typingStill+" zoe") || !strings.Contains(frame, typingStill+" yan") {
		t.Fatalf("posting did not remove only zoe:\n%s", frame)
	}

	typersRow(t, m,
		typer("zoe", "general", 0, at.Add(5*time.Second)),
		typer("yan", "general", 0, at.Add(9*time.Second)),
	)
	frame = strings.Join(assertFrame(t, m, 50, 30), "\n")
	if !strings.Contains(frame, typingStill+" zoe, yan") {
		t.Fatalf("both names are not shown:\n%s", frame)
	}
	pinNow(t, at.Add(6*time.Second))
	_, _ = m.Update(typersTickMsg{})
	frame = strings.Join(assertFrame(t, m, 50, 30), "\n")
	if strings.Contains(frame, typingStill+" zoe") || !strings.Contains(frame, typingStill+" yan") {
		t.Fatalf("expiry removed the wrong names:\n%s", frame)
	}
	pinNow(t, at.Add(10*time.Second))
	_, _ = m.Update(typersTickMsg{})
	frame = strings.Join(assertFrame(t, m, 50, 30), "\n")
	if strings.Contains(frame, typingStill+" yan") || strings.Contains(frame, typingStill) || strings.Contains(frame, typingFrames[0]) {
		t.Fatalf("the indicator stayed after the final expiry:\n%s", frame)
	}
}

func TestTypingChannelAndThreadStaySeparate(t *testing.T) {
	at := time.Now()
	m, s, mine, _ := reviseFixture(t, 50, 30)
	pinNow(t, at)
	ctx := context.Background()
	if _, err := s.Post(ctx, bus.PostInput{Re: mine.ID, Channel: "general", Author: "bo", Text: "a reply"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Typing(ctx, "zoe", "general", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Typing(ctx, "yan", "general", mine.ID); err != nil {
		t.Fatal(err)
	}
	follow(t, m)
	frame := strings.Join(assertFrame(t, m, 50, 30), "\n")
	if !strings.Contains(frame, typingStill+" zoe") || strings.Contains(frame, typingStill+" yan") || strings.Contains(frame, "yan") {
		t.Fatalf("the channel shows the thread's typer:\n%s", frame)
	}
	selectRoot(t, m, mine.ID)
	press(m, "enter")
	frame = strings.Join(assertFrame(t, m, 50, 30), "\n")
	if !strings.Contains(frame, typingStill+" yan") || strings.Contains(frame, typingStill+" zoe") || strings.Contains(frame, "zoe") {
		t.Fatalf("the thread shows the channel's typer:\n%s", frame)
	}
}

func TestTypingPhoneTapsWithIndicator(t *testing.T) {
	for _, size := range [][2]int{{40, 20}, {50, 30}} {
		w, h := size[0], size[1]
		m, s, mine, _ := reviseFixture(t, w, h)
		at := time.Now()
		pinNow(t, at)
		ctx := context.Background()
		if _, err := s.Post(ctx, bus.PostInput{Re: mine.ID, Channel: "general", Author: "bo", Text: "a reply"}); err != nil {
			t.Fatal(err)
		}
		typersRow(t, m, typer("zoe", "general", 0, at.Add(time.Hour)))
		frame := assertFrame(t, m, w, h)
		bar := rowWith(t, frame, "Reply")
		if !strings.Contains(frame[bar-m.buttonRows()/2-1], typingStill+" zoe") {
			t.Fatalf("%dx%d: the typing row is not above the bar:\n%s", w, h, strings.Join(frame, "\n"))
		}
		touch(t, m, tapSteps(w*5/8, bar)...)
		if m.actions == nil {
			t.Fatalf("%dx%d: React tap missed with the typing row shown", w, h)
		}
		press(m, "esc")
		frame = assertFrame(t, m, w, h)
		bar = rowWith(t, frame, "Reply")
		touch(t, m, tapSteps(w/8, bar)...)
		if m.mode != ModeInsert || !m.replying {
			t.Fatalf("%dx%d: Reply tap missed with the typing row shown: mode %v replying %v", w, h, m.mode, m.replying)
		}

		sm, _, _, _ := reviseFixture(t, w, h)
		sat := time.Now()
		pinNow(t, sat)
		typersRow(t, sm, typer("zoe", "general", 0, sat.Add(time.Hour)))
		sx, sy := cellOf(t, sm, "➤")
		touch(t, sm, tapSteps(sx, sy)...)
		if sm.mode != ModeInsert || sm.replying {
			t.Fatalf("%dx%d: send tap did not open the composer: mode %v", w, h, sm.mode)
		}
		if frame := strings.Join(assertFrame(t, sm, w, h), "\n"); !strings.Contains(frame, typingStill+" zoe") {
			t.Fatalf("%dx%d: the typing row vanished while writing:\n%s", w, h, frame)
		}
		press(sm, "Sent by tap.")
		sx, sy = cellOf(t, sm, "➤")
		touch(t, sm, tapSteps(sx, sy)...)
		if sm.composer.Value() != "" || sm.mode != ModeNormal || !hasText(t, sm.store, "Sent by tap.") {
			t.Fatalf("%dx%d: send tap missed with the typing row shown: draft %q mode %v", w, h, sm.composer.Value(), sm.mode)
		}
	}
}

func TestTypingKeepsPositionWithoutActionBar(t *testing.T) {
	at := time.Now()
	m, _, _, _ := reviseFixture(t, 120, 32)
	pinNow(t, at)
	typersRow(t, m,
		typer("cody", "general", 0, at.Add(time.Hour)),
		typer("rex", "general", 0, at.Add(time.Hour)),
		typer("fives", "general", 0, at.Add(time.Hour)),
	)
	frame := assertFrame(t, m, 120, 32)
	joined := strings.Join(frame, "\n")
	if strings.Contains(joined, "Reply") || strings.Contains(joined, "React") {
		t.Fatalf("the wide frame shows the phone action bar:\n%s", joined)
	}
	row := rowWith(t, frame, typingStill+" cody, rex, fives")
	if !strings.Contains(frame[row+1], "╭") {
		t.Fatalf("the typing row left its place above the composer:\n%s", joined)
	}
}
