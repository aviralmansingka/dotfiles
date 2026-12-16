package holotable

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

var benchChannels = []string{
	"general", "commander", "random", "ops", "design",
	"m/dotfiles/bus-store", "m/dotfiles/holotable-comms", "m/dotfiles/pi-live",
	"m/rex/tabs", "m/rex/worktrees",
}

var benchAuthors = []string{human, cmdr, capBS, capHC, trpBS, trpHT, trpHT2, judgBS}

const benchMessages = 1000

func seedBench(tb testing.TB, s bus.Store) {
	tb.Helper()
	ctx := context.Background()
	for _, ch := range benchChannels {
		if err := s.CreateChannel(ctx, ch, false, human); err != nil {
			tb.Fatal(err)
		}
	}
	if err := s.Follow(ctx, human, bus.FollowTarget{Channel: "general"}); err != nil {
		tb.Fatal(err)
	}
	roots := map[string][]int64{}
	for i := range benchMessages {
		ch := benchChannels[i%len(benchChannels)]
		in := bus.PostInput{
			Channel: ch,
			Author:  benchAuthors[i%len(benchAuthors)],
			Text: fmt.Sprintf("Message %d in #%s: the store keeps every thread in order and the holotable renders it, "+
				"wrapping long lines at the pane's width so nothing is cut.", i, ch),
		}
		switch {
		case i%7 == 0:
			in.Text += "\nSecond line: `go test ./...` passes.\nThird line: ship it after the tape renders."
		case i%5 == 0:
			in.Text = "@aviral please look at " + in.Text
			in.Mentions = []string{human}
		}
		switch i % 6 {
		case 1:
			in.Labels = step(fmt.Sprintf("S%02d", i%9+1))
		case 4:
			in.Labels = decision(fmt.Sprintf("S%02d", i%9+1))
		}
		if rs := roots[ch]; len(rs) > 0 && i%3 != 0 {
			in.Re = rs[(i/len(benchChannels))%len(rs)]
		}
		res, err := s.Post(ctx, in)
		if err != nil {
			tb.Fatal(err)
		}
		if in.Re == 0 {
			roots[ch] = append(roots[ch], res.Message.ID)
		}
	}
}

func benchModel(tb testing.TB, w, h int) (*Model, bus.Store) {
	tb.Helper()
	s := tempStore(tb)
	seedBench(tb, s)
	m := open(tb, s, DemoUser, w, h)
	press(m, "enter")
	if !strings.Contains(m.Render(), "Message ") || m.threadID == 0 {
		tb.Fatalf("the seeded channel did not open:\n%s", m.Render())
	}
	return m, s
}

func BenchmarkRender(b *testing.B) {
	for _, size := range [][2]int{{50, 30}, {120, 40}, {160, 45}} {
		b.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(b *testing.B) {
			m, _ := benchModel(b, size[0], size[1])
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				m.Render()
			}
		})
	}
}

func BenchmarkKeystrokeRender(b *testing.B) {
	m, _ := benchModel(b, 160, 45)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		if i%40 < 20 {
			press(m, "j")
		} else {
			press(m, "k")
		}
		m.Render()
	}
}

func BenchmarkLiveMessageRender(b *testing.B) {
	m, s := benchModel(b, 160, 45)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		res, err := s.Post(ctx, bus.PostInput{Channel: "general", Author: capBS, Text: fmt.Sprintf("Live %d: S04 is in review.", i)})
		if err != nil {
			b.Fatal(err)
		}
		_, cmd := m.Update(liveMsg{head: res.Message.ID})
		drain(m, cmd)
		m.Render()
	}
}

// The target is under 8 ms per frame at 160x45 with 1000 messages; the
// budget leaves room for slow CI machines and the race detector.
func TestRenderBudgetWithThousandMessages(t *testing.T) {
	const budget = 50 * time.Millisecond
	m, _ := benchModel(t, 160, 45)
	m.Render()
	const frames = 20
	start := time.Now()
	for range frames {
		m.Render()
	}
	if per := time.Since(start) / frames; per > budget {
		t.Fatalf("Render at 160x45 with %d messages took %v per frame, budget %v", benchMessages, per, budget)
	}
}
