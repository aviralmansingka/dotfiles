package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

type lookoutDesk struct {
	*openDesk
	look  *sortie.Lookout
	beats *clockBeats
	bus   *flakyBus
	at    time.Time
}

func newLookoutDesk(t *testing.T) *lookoutDesk {
	t.Helper()
	d, _ := newPaneDesk(t)
	t.Setenv("USER", watchUser)
	l := &lookoutDesk{openDesk: d, beats: &clockBeats{at: map[string]time.Time{}}, bus: &flakyBus{Fake: bustest.NewFake()}, at: time.Now().UTC()}
	must(t, l.bus.RegisterActor(context.Background(), watchCommander, ""))
	d.s.Beats, d.s.Bus = l.beats, func() (bus.Store, error) { return l.bus, nil }
	d.ledger(t, func(r *mission.Record) {
		r.State.Status = mission.StatusRunning
		a := &r.State.Attempts[0]
		a.Status, a.Ended, a.ProcessExited, a.PID, a.Seat = mission.AttemptRunning, "", false, os.Getpid(), d.trooperAt
		r.State.Attempts = r.State.Attempts[:1]
	})
	l.look = d.s.lookout()
	l.beat(t, l.at)
	return l
}

func (d *lookoutDesk) beat(t *testing.T, at time.Time) {
	t.Helper()
	must(t, d.beats.Beat(ledger.CaptainBeat(load(t, d.s, d.h)), at))
}

func (d *lookoutDesk) until(t *testing.T, from, to time.Duration) (back []sortie.CaptainView, err error) {
	t.Helper()
	for at := from; at <= to; at += 30 * time.Second {
		v, e := d.look.Look(d.at.Add(at), time.Time{})
		back, err = append(back, v...), errors.Join(err, e)
	}
	return back, err
}

func (d *lookoutDesk) lost() []bus.Message {
	var out []bus.Message
	for _, m := range d.bus.Messages() {
		if m.Labels["mission.event"] == "captain-lost" {
			out = append(out, m)
		}
	}
	return out
}

func (d *lookoutDesk) seated() []string {
	var out []string
	for _, call := range append(d.rex.args("session.new_window"), d.rex.args("session.new_split")...) {
		_, line := paneSpec(call)
		out = append(out, line)
	}
	return out
}

func assertCaptainLost(t *testing.T, d *lookoutDesk, cause string) {
	t.Helper()
	ms := d.lost()
	if len(ms) != 1 || ms[0].Channel != "m/"+d.h || ms[0].Author != watchUser+"/captain-test-mission" || !slices.Equal(ms[0].Mentions, []string{watchUser, watchCommander}) || !strings.Contains(ms[0].Text, cause) {
		t.Fatalf("want one post tagging the commander and the general with %q: %+v", cause, ms)
	}
	if r := d.bus.reports; len(r) != 1 || r[0].Event != bus.ReportCaptainLost || r[0].Message != ms[0].ID || r[0].Mission != d.h || !strings.Contains(r[0].Detail, cause) {
		t.Fatalf("want one report of the lost captain with %q: %+v", cause, r)
	}
}

func TestASilentCaptainIsRevivedOnceWithItsSession(t *testing.T) {
	d := newLookoutDesk(t)
	before := load(t, d.s, d.h)
	d.rex.close(d.captainB)
	back, e := d.until(t, 0, ledger.LiveWindow-30*time.Second)
	must(t, e)
	if len(back) != 0 || len(d.seated()) != 0 {
		t.Fatalf("revived early: %+v", back)
	}
	back, e = d.until(t, ledger.LiveWindow, ledger.LiveWindow)
	must(t, e)
	if len(back) != 1 || back[0].Handle != d.h || len(back[0].Runs) != 0 {
		t.Fatalf("revived %+v", back)
	}
	d.beat(t, d.at.Add(4*time.Minute))
	if back, e = d.until(t, ledger.LiveWindow+30*time.Second, 5*time.Minute); e != nil || len(back) != 0 {
		t.Fatalf("a revived captain was revived again: %+v, %v", back, e)
	}
	lines, after := d.seated(), load(t, d.s, d.h)
	if len(lines) != 1 || !strings.Contains(lines[0], "'captain' '"+d.h+"' '--sortie' '1' '--resume'") {
		t.Fatalf("seated %q", lines)
	}
	if after.State.Sortie != 1 || after.State.Sorties[0].Session != before.State.Sorties[0].Session {
		t.Fatalf("sorties = %+v", after.State.Sorties)
	}
	if f := d.rex.floats; len(d.rex.windows["dotfiles"]) != 1 || len(f) != 1 || f[0].block != d.trooperAt.Block || f[0].state != "minimized" || f[0].window != after.State.Sorties[0].Seat.Window {
		t.Fatalf("the trooper does not float minimized over the captain's one tab: %+v %q", f, d.rex.windows["dotfiles"])
	}
	was, is := before.State.Attempts[0], after.State.Attempts[0]
	if len(after.State.Attempts) != 1 || is.ID != was.ID || is.Status != was.Status || is.PID != was.PID || is.Seat.Block != was.Seat.Block || len(d.rex.args("session.new_layer")) != 0 {
		t.Fatalf("the trooper changed: %+v", is)
	}
	if len(d.lost()) != 0 {
		t.Fatalf("a revival was reported: %+v", d.lost())
	}
}

func TestASilentCaptainOfAParkedMissionIsRevivedAndStaysParked(t *testing.T) {
	d := newLookoutDesk(t)
	d.ledger(t, func(r *mission.Record) {
		r.State.Status = mission.StatusParked
		r.State.Parked = &mission.Park{Target: "dotfiles/other", Note: "wait for the merge", Actor: "general", At: mission.Now()}
	})
	d.rex.close(d.captainB)
	back, e := d.until(t, 0, ledger.LiveWindow)
	must(t, e)
	if len(back) != 1 || back[0].Handle != d.h || len(d.seated()) != 1 {
		t.Fatalf("revived %+v, seated %q", back, d.seated())
	}
	after := load(t, d.s, d.h)
	if after.State.Status != mission.StatusParked || after.State.Parked == nil || after.State.Parked.Target != "dotfiles/other" {
		t.Fatalf("after revival: %s %+v", after.State.Status, after.State.Parked)
	}
}

func TestAHungCaptainsPaneClosesAfterItsReplacementOpens(t *testing.T) {
	d := newLookoutDesk(t)
	back, e := d.until(t, 0, ledger.LiveWindow)
	must(t, e)
	closed := d.rex.args("block.close")
	if len(back) != 1 || len(d.seated()) != 1 || len(closed) != 1 || closed[0]["block_id"] != d.captainB {
		t.Fatalf("back = %+v, closed = %+v", back, closed)
	}
	if back[0].Seat.Block == d.captainB || back[0].Seat.Window != d.captainW {
		t.Fatalf("seat = %+v", back[0].Seat)
	}
}

func TestAHealthyCaptainIsNeverTouched(t *testing.T) {
	d := newLookoutDesk(t)
	before := load(t, d.s, d.h).State.Revision
	for at := time.Duration(0); at < 20*time.Minute; at += 30 * time.Second {
		d.beat(t, d.at.Add(at-ledger.LiveWindow+time.Second))
		if back, e := d.until(t, at, at); e != nil || len(back) != 0 {
			t.Fatalf("at %s: %+v, %v", at, back, e)
		}
	}
	if len(d.seated()) != 0 || len(d.lost()) != 0 || load(t, d.s, d.h).State.Revision != before {
		t.Fatal("a healthy captain was touched")
	}
}

func TestACaptainThatCannotBeRevivedIsReportedOnce(t *testing.T) {
	t.Run("rex refuses", func(t *testing.T) {
		d := newLookoutDesk(t)
		d.rex.down = true
		if back, e := d.until(t, 0, 30*time.Minute); e == nil || len(back) != 0 {
			t.Fatalf("back = %+v, %v", back, e)
		}
		assertCaptainLost(t, d, "no Rex server")
	})
	t.Run("it goes silent again", func(t *testing.T) {
		d := newLookoutDesk(t)
		d.rex.close(d.captainB)
		back, e := d.until(t, 0, 30*time.Minute)
		must(t, e)
		if len(back) != 1 || len(d.seated()) != 1 {
			t.Fatalf("revived %d times", len(d.seated()))
		}
		assertCaptainLost(t, d, "it went silent again")
	})
	t.Run("the bus misses the first post", func(t *testing.T) {
		d := newLookoutDesk(t)
		d.rex.down = true
		d.bus.fail = func(bus.PostInput) error { return errBusDown }
		if _, e := d.until(t, 0, 5*time.Minute); !errors.Is(e, errBusDown) {
			t.Fatal(e)
		}
		d.bus.fail = nil
		_, _ = d.until(t, 5*time.Minute+30*time.Second, 10*time.Minute)
		assertCaptainLost(t, d, "it went silent again")
	})
}

func TestACaptainLostAgainMuchLaterIsRevivedAgain(t *testing.T) {
	d := newLookoutDesk(t)
	d.rex.close(d.captainB)
	_, e := d.until(t, 0, ledger.LiveWindow)
	must(t, e)
	d.beat(t, d.at.Add(time.Hour))
	back, e := d.until(t, time.Hour, time.Hour+ledger.LiveWindow)
	must(t, e)
	if len(back) != 1 || len(d.lost()) != 0 {
		t.Fatalf("back = %+v, posts = %+v", back, d.lost())
	}
}

func TestCaptainsTheLookoutLeavesAlone(t *testing.T) {
	for name, change := range map[string]func(*mission.Record){
		"stopped":           func(r *mission.Record) { r.State.Status = mission.StatusStopped },
		"succeeded":         func(r *mission.Record) { r.State.Status = mission.StatusSucceeded },
		"canceled":          func(r *mission.Record) { r.State.Status = mission.StatusCanceled },
		"another machine's": func(r *mission.Record) { r.State.Sorties[0].Machine = "elsewhere" },
	} {
		t.Run(name, func(t *testing.T) {
			d := newLookoutDesk(t)
			d.ledger(t, change)
			d.rex.close(d.captainB)
			if back, e := d.until(t, 0, time.Hour); e != nil || len(back) != 0 || len(d.seated()) != 0 || len(d.lost()) != 0 {
				t.Fatalf("back = %+v, %v; posts = %+v", back, e, d.lost())
			}
		})
	}
	t.Run("never beat", func(t *testing.T) {
		d := newLookoutDesk(t)
		clear(d.beats.at)
		if back, e := d.until(t, 0, time.Hour); e != nil || len(back) != 0 {
			t.Fatalf("a captain from before heartbeats was revived: %+v, %v", back, e)
		}
	})
	t.Run("machine asleep", func(t *testing.T) {
		d := newLookoutDesk(t)
		_, e := d.until(t, 0, time.Minute)
		must(t, e)
		if back, e := d.until(t, time.Hour, time.Hour+time.Minute); e != nil || len(back) != 0 {
			t.Fatalf("revived before it could beat again: %+v, %v", back, e)
		}
	})
}
