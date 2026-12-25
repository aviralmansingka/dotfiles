package main

import (
	"os"
	"strings"
	"testing"
	"time"

	dispatchapp "mission.local/prototype/internal/app/dispatch"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/domain/mission"
)

func TestARepoAndAMissionsLabelNameTheMachineThatRunsThem(t *testing.T) {
	s, h := fixture(t)
	here := s.Git.Machine()
	crew := &dispatchapp.LedgerCrew{Worktree: s.worktree()}
	home := func(want string) {
		t.Helper()
		if got, e := crew.Home("m/" + h); e != nil || got != want {
			t.Fatalf("home = %q, %v; want %q", got, e, want)
		}
	}
	home("")
	_, e := generalCLI(t, s, "repo", "machine", "dotfiles", "devbox")
	wantCode(t, e, "no_checkout")
	_, e = s.Store.Registry.PutMissionRepo(t.Context(), mission.Repo{Slug: "dotfiles", Bindings: map[string]string{"devbox": "/home/a/dotfiles"}})
	must(t, e)
	_, e = generalCLI(t, s, "repo", "machine", "dotfiles", "devbox")
	must(t, e)
	home("devbox")
	if got, e := crew.Home("m/dotfiles/not-defined-yet"); e != nil || got != "devbox" {
		t.Fatalf("a channel with no record yet = %q, %v", got, e)
	}
	for _, channel := range []string{"general", "m/unregistered/x"} {
		if got, e := crew.Home(channel); e != nil || got != "" {
			t.Fatalf("%s = %q, %v", channel, got, e)
		}
	}
	_, e = generalCLI(t, s, "start", h)
	wantCode(t, e, "wrong_machine")
	if !strings.Contains(e.Error(), "devbox") {
		t.Fatal(e)
	}
	_, e = s.ledger().Update(h, func(r *mission.Record) error {
		r.Mission.Labels = mission.Labels{"machine": here}
		return nil
	})
	must(t, e)
	home(here)
	_, e = generalCLI(t, s, "repo", "machine", "dotfiles", "any")
	must(t, e)
	if r, e := s.Store.Repo("dotfiles"); e != nil || r.Machine != "" || r.Bindings["devbox"] == "" {
		t.Fatalf("after any: %+v, %v", r, e)
	}
}

func TestARestartedMachineBringsBackItsCaptainAndRunningStep(t *testing.T) {
	d, _ := newPaneDesk(t)
	d.ledger(t, func(r *mission.Record) {
		r.State.Status = mission.StatusRunning
		a := &r.State.Attempts[0]
		a.Status, a.Ended, a.ProcessExited, a.PID = mission.AttemptRunning, "", false, os.Getpid()
	})
	later := time.Now().Add(time.Minute)
	back, e := (sortie.Recovery{Sorties: d.s.sorties()}).Recover(time.Time{})
	must(t, e)
	if len(back) != 0 {
		t.Fatalf("a seated captain was seated again: %+v", back)
	}
	d.rex.restart()
	d.rex.log = nil
	back, e = (sortie.Recovery{Sorties: d.s.sorties()}).Recover(later)
	must(t, e)
	if len(back) != 1 || back[0].Handle != d.h || len(back[0].Runs) != 1 {
		t.Fatalf("recovered %+v", back)
	}
	windows := append(d.rex.args("session.new_window"), d.rex.args("session.new_split")...)
	layers := d.rex.args("session.new_layer")
	if len(windows) != 1 || len(layers) != 1 {
		t.Fatalf("windows = %+v, layers = %+v", windows, layers)
	}
	if _, line := paneSpec(windows[0]); !strings.Contains(line, "'captain' '"+d.h+"' '--sortie' '1' '--resume'") {
		t.Fatalf("the captain runs %s", line)
	}
	if _, line := paneSpec(layers[0]); !strings.Contains(line, "--here --resume") {
		t.Fatalf("the step runs %s", line)
	}
	if back, e = (sortie.Recovery{Sorties: d.s.sorties()}).Recover(later); e != nil || len(back) != 0 {
		t.Fatalf("a second pass recovered %+v, %v", back, e)
	}
}

func TestAnotherMachinesMissionAndAStoppedOneAreNotRecovered(t *testing.T) {
	for name, change := range map[string]func(*mission.Record){
		"elsewhere": func(r *mission.Record) { r.State.Sorties[0].Machine = "elsewhere" },
		"stopped":   func(r *mission.Record) { r.State.Status = mission.StatusStopped },
		"succeeded": func(r *mission.Record) { r.State.Status = mission.StatusSucceeded },
	} {
		d, _ := newPaneDesk(t)
		d.ledger(t, func(r *mission.Record) { r.State.Status = mission.StatusRunning; change(r) })
		d.rex.restart()
		if back, e := (sortie.Recovery{Sorties: d.s.sorties()}).Recover(time.Now()); e != nil || len(back) != 0 {
			t.Fatalf("%s: recovered %+v, %v", name, back, e)
		}
	}
}
