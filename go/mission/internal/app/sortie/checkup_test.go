package sortie

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type desk struct {
	*testApp
	h   string
	dir string
	at  time.Time
}

func checkupDesk(t *testing.T, status mission.MissionStatus, labels mission.Labels) *desk {
	t.Helper()
	s, h := fixture(t, labels)
	d := &desk{testApp: s, h: h, at: time.Now().Truncate(time.Second)}
	d.set(t, func(r *mission.Record) {
		r.State.Status, r.State.Sortie = status, 1
		r.State.Sorties = []mission.Sortie{{Number: 1, Machine: s.Host.Machine(), Session: "/tmp/captain.jsonl", Seat: &mission.Seat{Mux: "rex", Block: "block:captain"}}}
		switch status {
		case mission.StatusParked:
			r.State.Parked = &mission.Park{Target: "dotfiles/other", Note: "needs its API", Actor: "captain-test-mission", At: d.stamp(0)}
		case mission.StatusMerging:
			r.State.Merge = &mission.Merge{Since: d.stamp(0), Detail: "checks running"}
			r.State.PullRequest = &mission.PullRequest{URL: "https://github.com/acme/widgets/pull/7", Number: 7}
		}
	})
	r, e := s.Load(h)
	must(t, e)
	d.dir, e = checkupDir(s.Files, r, 1)
	must(t, e)
	d.turn(t, "idle", 0)
	return d
}

func (d *desk) stamp(after time.Duration) string {
	return d.at.Add(after).UTC().Format(time.RFC3339Nano)
}

func (d *desk) set(t *testing.T, change func(*mission.Record)) {
	t.Helper()
	_, e := d.Records.Update(d.h, "test", func(r *mission.Record) error { change(r); return nil })
	must(t, e)
}

func (d *desk) turn(t *testing.T, state string, after time.Duration) {
	t.Helper()
	must(t, os.MkdirAll(d.dir, 0o755))
	file := filepath.Join(d.dir, turnFile)
	must(t, os.WriteFile(file, []byte(state), 0o644))
	must(t, os.Chtimes(file, d.at.Add(after), d.at.Add(after)))
}

func (d *desk) look(t *testing.T, every, after time.Duration) string {
	t.Helper()
	must(t, Checkups{Recovery: Recovery{d.Sorties}, Every: every}.Look(d.at.Add(after)))
	data, e := os.ReadFile(filepath.Join(d.dir, checkFile))
	if os.IsNotExist(e) {
		return ""
	}
	must(t, e)
	must(t, os.Remove(filepath.Join(d.dir, checkFile)))
	var check struct{ Handle, Text string }
	must(t, json.Unmarshal(data, &check))
	if check.Handle != d.h {
		t.Fatalf("check for %q", check.Handle)
	}
	return check.Text
}

func TestATimedCheckComesWhileAQuestionAboutThePullRequestWaits(t *testing.T) {
	d := checkupDesk(t, mission.StatusMerging, nil)
	d.set(t, func(r *mission.Record) { r.State.Status, r.State.Question = mission.StatusWaiting, "Please merge it" })
	if got := d.look(t, time.Hour, 59*time.Minute); got != "" {
		t.Fatalf("early check: %s", got)
	}
	got := d.look(t, time.Hour, 61*time.Minute)
	for _, want := range []string{"checks running", "pull/7", "Do not ask it again"} {
		if !strings.Contains(got, want) {
			t.Errorf("the check lacks %q:\n%s", want, got)
		}
	}
}

func (d *desk) posts(t *testing.T) int {
	t.Helper()
	b, e := d.Bus()
	must(t, e)
	got, e := b.Read(t.Context(), bus.ReadFilter{Limit: 200})
	must(t, e)
	return len(got)
}

func TestATimedCheckComesAsOftenAsItIsSet(t *testing.T) {
	const standard = mission.DefaultCheckEvery
	for name, c := range map[string]struct {
		labels mission.Labels
		park   string
		config time.Duration
		want   time.Duration
	}{
		"default":       {nil, "", standard, 30 * time.Minute},
		"config":        {nil, "", 20 * time.Minute, 20 * time.Minute},
		"label":         {mission.Labels{"check_every": "15m"}, "", standard, 15 * time.Minute},
		"this wait":     {mission.Labels{"check_every": "15m"}, "10m", standard, 10 * time.Minute},
		"off":           {mission.Labels{"check_every": "off"}, "", standard, 0},
		"off this wait": {nil, "off", standard, 0},
	} {
		t.Run(name, func(t *testing.T) {
			d := checkupDesk(t, mission.StatusParked, c.labels)
			d.set(t, func(r *mission.Record) { r.State.Parked.CheckEvery = c.park })
			before := d.posts(t)
			if c.want == 0 {
				if got := d.look(t, c.config, 48*time.Hour); got != "" {
					t.Fatalf("a check came: %s", got)
				}
				return
			}
			if got := d.look(t, c.config, c.want-time.Second); got != "" {
				t.Fatal("the check came early")
			}
			r, e := d.Load(d.h)
			must(t, e)
			if next := r.State.NextCheck(); !next.Equal(d.at.Add(c.want)) {
				t.Fatalf("next check %s, want %s", next, d.at.Add(c.want))
			}
			text := d.look(t, c.config, c.want)
			for _, want := range []string{r.Mission.Goal, "waits for dotfiles/other", "needs its API", "It has waited since " + d.at.UTC().Format("2006-01-02 15:04"), "mission unpark " + d.h} {
				if !strings.Contains(text, want) {
					t.Errorf("the check lacks %q:\n%s", want, text)
				}
			}
			if got := d.look(t, c.config, c.want+time.Minute); got != "" {
				t.Fatal("a second check came right after the first")
			}
			if after := d.posts(t); after != before {
				t.Fatalf("timed checks wrote %d posts", after-before)
			}
		})
	}
}

func TestATimedCheckWaitsForTheCaptainsTurn(t *testing.T) {
	d := checkupDesk(t, mission.StatusMerging, nil)
	d.turn(t, turnBusy, 0)
	if got := d.look(t, 30*time.Minute, 5*time.Hour); got != "" {
		t.Fatal("a captain in a turn was woken")
	}
	d.turn(t, "idle", 5*time.Hour)
	if got := d.look(t, 30*time.Minute, 5*time.Hour+29*time.Minute); got != "" {
		t.Fatal("the wait is not counted from the last turn")
	}
	if got := d.look(t, 30*time.Minute, 5*time.Hour+30*time.Minute); !strings.Contains(got, "checks running") || !strings.Contains(got, "pull/7") || !strings.Contains(got, "mission fix "+d.h) {
		t.Fatalf("check: %s", got)
	}
}

func TestALongOutageGivesOneCheck(t *testing.T) {
	d := checkupDesk(t, mission.StatusParked, nil)
	if got := d.look(t, 30*time.Minute, 72*time.Hour); got == "" {
		t.Fatal("no check after the outage")
	}
	for _, after := range []time.Duration{0, time.Second, time.Minute} {
		if got := d.look(t, 30*time.Minute, 72*time.Hour+after); got != "" {
			t.Fatalf("another check %s later", after)
		}
	}
}

func TestOnlyTheCaptainsMachineChecksAMissionThatWaits(t *testing.T) {
	for _, status := range []mission.MissionStatus{mission.StatusRunning, mission.StatusWaiting, mission.StatusStopped} {
		if got := checkupDesk(t, status, nil).look(t, 30*time.Minute, 48*time.Hour); got != "" {
			t.Errorf("a %s mission got a check", status)
		}
	}
	d := checkupDesk(t, mission.StatusParked, nil)
	d.set(t, func(r *mission.Record) { r.State.Sorties[0].Machine = "elsewhere" })
	if got := d.look(t, 30*time.Minute, 48*time.Hour); got != "" {
		t.Error("another machine sent the check")
	}
}

func TestACheckThatFoundNothingOnlyTouchesTheLedger(t *testing.T) {
	d := checkupDesk(t, mission.StatusParked, nil)
	d.look(t, 30*time.Minute, time.Hour)
	before := d.posts(t)
	checks := Checkups{Recovery: Recovery{d.Sorties}}
	_, e := checks.Checked(d.h, "Still open.", "captain-other")
	wantCode(t, e, "forbidden")
	_, e = checks.Checked(d.h, "Still open.", "captain-test-mission")
	must(t, e)
	r, e := d.Load(d.h)
	must(t, e)
	if c := r.State.Checkup; c == nil || c.Found != "Still open." || c.At != d.stamp(time.Hour) {
		t.Fatalf("checkup %+v", c)
	}
	if after := d.posts(t); after != before {
		t.Fatalf("the check wrote %d posts", after-before)
	}
	if got := d.look(t, 30*time.Minute, 2*time.Hour); !strings.Contains(got, "Your last check found: Still open.") {
		t.Fatalf("the next check: %s", got)
	}
}
