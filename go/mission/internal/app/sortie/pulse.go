package sortie

import (
	"context"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type captainPulse struct {
	*Captains
	record   mission.Record
	answered time.Time
}

func (p *captainPulse) beat(now time.Time) {
	if live, e := p.live(); e != nil || live {
		p.answered = now
	}
	if !p.answered.IsZero() && now.Sub(p.answered) >= ledger.LiveWindow {
		return
	}
	if e := p.Beats.Beat(ledger.CaptainBeat(p.record), now); e != nil {
		p.Ledger.Log(p.record, "", e)
	}
}

func (p *captainPulse) live() (bool, error) {
	b, e := p.Bus()
	if e != nil {
		return false, e
	}
	actor, e := ledger.Actor(ledger.CaptainName(p.record))
	if e != nil {
		return false, e
	}
	presence, ok := b.(interface {
		Live(ctx context.Context, actor string) (bool, error)
	})
	if !ok {
		return false, nil
	}
	return presence.Live(context.Background(), actor)
}
