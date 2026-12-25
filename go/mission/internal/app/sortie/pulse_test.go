package sortie

import (
	"context"
	"testing"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

type presentBus struct {
	*bustest.Fake
	live bool
}

func (p *presentBus) Live(context.Context, string) (bool, error) { return p.live, nil }

type lastBeat struct{ at time.Time }

func (b *lastBeat) Beat(_ string, at time.Time) error { b.at = at; return nil }

func (b *lastBeat) LastBeat(string) (time.Time, bool, error) { return b.at, !b.at.IsZero(), nil }

func TestACaptainStopsBeatingWhenItsPiStopsAnswering(t *testing.T) {
	t.Setenv("USER", "tester")
	r := mission.Record{Handle: "dotfiles/x", Mission: mission.Mission{Slug: "x"}}
	r.State.Sortie = 1
	b, beats, at := &presentBus{Fake: bustest.NewFake()}, &lastBeat{}, time.Now()
	p := captainPulse{Captains: &Captains{Beats: beats, Bus: func() (bus.Store, error) { return b, nil }}, record: r}
	expect := func(after time.Duration, live, want bool) {
		t.Helper()
		b.live = live
		p.beat(at.Add(after))
		if got := beats.at.Equal(at.Add(after)); got != want {
			t.Fatalf("after %s with live %v: beat %v, want %v", after, live, got, want)
		}
	}
	expect(0, false, true)
	expect(10*time.Minute, false, true)
	expect(11*time.Minute, true, true)
	expect(11*time.Minute+ledger.LiveWindow-time.Second, false, true)
	expect(11*time.Minute+ledger.LiveWindow, false, false)
	expect(20*time.Minute, false, false)
	expect(21*time.Minute, true, true)
}
