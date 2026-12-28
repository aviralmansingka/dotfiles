package main

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func (d *delegateDesk) delivered(want ...string) {
	d.t.Helper()
	for _, h := range []string{"dotfiles/spinner", "dotfiles/reboot", "dotfiles/landing", "dotfiles/done", "dotfiles/idle", "ops/reboot"} {
		n := 0
		for _, w := range want {
			if w == h {
				n = 1
			}
		}
		if ms := d.read("m/" + h); len(ms) != n {
			d.t.Fatalf("%s got %d deliveries, want %d", h, len(ms), n)
		}
	}
}

func manyMissions(t *testing.T) *delegateDesk {
	d := newDelegateDesk(t)
	d.mission("dotfiles", "spinner", mission.StatusRunning, 0)
	d.mission("dotfiles", "reboot", mission.StatusWaiting, 0)
	d.mission("dotfiles", "landing", mission.StatusMerging, 0)
	d.mission("dotfiles", "done", mission.StatusSucceeded, 0)
	d.mission("dotfiles", "idle", mission.StatusReady, 0)
	d.mission("ops", "reboot", mission.StatusRunning, 0)
	return d
}

func TestOneMessageReachesEveryNamedCaptainOnce(t *testing.T) {
	d := manyMissions(t)
	source := d.post("ana", "commander", "Ask both captains for a status.", nil)
	for i := range 2 {
		res, code := d.delegate(source.ID, "--mission", "spinner", "--mission", "dotfiles/reboot")
		if code != 0 || len(res.Data.Sent) != 2 || res.Data.Duplicate != (i == 1) {
			t.Fatalf("call %d = %+v (exit %d)", i+1, res, code)
		}
	}
	d.delivered("dotfiles/spinner", "dotfiles/reboot")
	receipts := 0
	for _, m := range d.read("commander") {
		if m.Labels["kind"] == "delegation" && strings.Contains(m.Text, "@captain-spinner") && strings.Contains(m.Text, "@captain-reboot") {
			receipts++
		}
	}
	if receipts != 1 {
		t.Fatalf("receipts naming both captains = %d, want 1", receipts)
	}
}

func TestOneMessageReachesTheProjectsRunningMissions(t *testing.T) {
	d := manyMissions(t)
	source := d.post("ana", "commander", "Tell every running mission that main is frozen.", nil)
	if res, code := d.delegate(source.ID, "--running"); code == 0 || res.Error.Code != "usage" {
		t.Fatalf("no project = %+v (exit %d)", res, code)
	}
	res, code := d.delegate(source.ID, "--running", "--project", "dotfiles")
	if code != 0 || len(res.Data.Sent) != 3 {
		t.Fatalf("running = %+v (exit %d)", res, code)
	}
	d.delivered("dotfiles/spinner", "dotfiles/reboot", "dotfiles/landing")
}

func TestRunningMeansTheProjectOfTheChat(t *testing.T) {
	d := manyMissions(t)
	chat := bus.CommanderChat("dotfiles")
	source := d.post("ana", chat, "Tell every running mission that main is frozen.", nil)
	if res, code := d.delegate(source.ID, "--running"); code != 0 || len(res.Data.Sent) != 3 {
		t.Fatalf("running = %+v (exit %d)", res, code)
	}
	d.delivered("dotfiles/spinner", "dotfiles/reboot", "dotfiles/landing")
	if got := d.read(chat); got[len(got)-1].Labels["kind"] != "delegation" {
		t.Fatalf("receipt is not in %s: %+v", chat, got)
	}
}

func TestOneUnclearNameSendsNothing(t *testing.T) {
	d := manyMissions(t)
	source := d.post("ana", "commander", "Ask the spinner and reboot captains.", nil)
	res, code := d.delegate(source.ID, "--mission", "spinner", "--mission", "reboot")
	if code == 0 || res.Error.Code != "ambiguous_target" {
		t.Fatalf("unclear = %+v (exit %d)", res, code)
	}
	d.delivered()
	last := d.read("commander")
	if q := last[len(last)-1]; !strings.Contains(q.Text, "dotfiles/reboot, ops/reboot") || strings.Contains(q.Text, "spinner") {
		t.Fatalf("question = %q", q.Text)
	}
	if res, code := d.delegate(source.ID, "--mission", "spinner", "--mission", "nowhere"); code == 0 || res.Error.Code != "not_found" {
		t.Fatalf("unknown = %+v (exit %d)", res, code)
	}
	d.delivered()
}
