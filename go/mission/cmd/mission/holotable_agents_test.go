package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ui/holotable"
)

func (d *openDesk) holotable(inRex bool) holotableAgents {
	return holotableAgents{
		load: func() (*app, error) { return d.s, nil },
		here: func() *mission.Seat {
			if !inRex {
				return nil
			}
			return &mission.Seat{Mux: "rex", Session: "session:dotfiles", Block: d.captainB}
		},
	}
}

func TestHolotableOMaximizesTheTrooperWhoWroteIt(t *testing.T) {
	d := newOpenDesk(t)
	r, e := d.holotable(true).Open(holotable.AgentTarget{Author: "aviral/" + openTrooper}, "aviral")
	must(t, e)
	if r.Flash != openTrooper+": maximized" || r.Copy != "" {
		t.Fatalf("flash %+v", r)
	}
}

func TestHolotableOFindsTheStepsAgentFromLabels(t *testing.T) {
	d := newOpenDesk(t)
	d.finish(t)
	r, e := d.holotable(true).Open(holotable.AgentTarget{Handle: d.h, Step: "S01", FromMessage: true}, "aviral")
	must(t, e)
	if r.Flash != openTrooper+": revived (from labels)" {
		t.Fatalf("a post about S01 revives S01's trooper: %+v", r)
	}
	d.rex.log = nil
	r, e = d.holotable(true).Open(holotable.AgentTarget{Handle: d.h, Step: "S02", FromMessage: true}, "aviral")
	must(t, e)
	if r.Flash != d.h+" S02 has no agent yet" || len(d.rex.log) != 0 {
		t.Fatalf("a step with no run: %+v %v", r, d.rex.log)
	}
}

func TestHolotableOOnAMissionStepDoesNotSayFromLabels(t *testing.T) {
	d := newOpenDesk(t)
	d.finish(t)
	r, e := d.holotable(true).Open(holotable.AgentTarget{Handle: d.h, Step: "S01"}, "aviral")
	must(t, e)
	if r.Flash != openTrooper+": revived" || len(d.rex.args("session.new_layer")) == 0 {
		t.Fatalf("a mission step revives its trooper without a labels note: %+v %v", r, d.rex.log)
	}
	d.rex.log = nil
	r, e = d.holotable(true).Open(holotable.AgentTarget{Handle: d.h, Step: "S02"}, "aviral")
	must(t, e)
	if r.Flash != d.h+" S02 has no agent yet" || len(d.rex.log) != 0 {
		t.Fatalf("a step with no run opens nothing: %+v %v", r, d.rex.log)
	}
}

func TestHolotableOShowsTheProjectsSessionWhenItIsNotThisOne(t *testing.T) {
	d := newOpenDesk(t)
	d.rex.sessions = append(d.rex.sessions, "desk")
	d.rex.windows["desk"] = []string{"holotable"}
	calls := fakeRemote(t, "exit 1")
	desk := d.holotable(true)
	desk.here = func() *mission.Seat {
		return &mission.Seat{Mux: "rex", Session: "session:desk", Block: d.rex.rootBlock("desk", "holotable")}
	}
	r, e := desk.Open(holotable.AgentTarget{Author: "aviral/" + openTrooper}, "aviral")
	must(t, e)
	got, _ := os.ReadFile(calls)
	if want := "rex do session.select session_id=session:dotfiles window_id=" + d.captainW; r.Flash != openTrooper+": maximized" || strings.TrimSpace(string(got)) != want {
		t.Fatalf("Rex shows the agent's session: %+v %q", r, got)
	}
}

func TestHolotableOOutsideRexCopiesTheCommand(t *testing.T) {
	d := newOpenDesk(t)
	r, e := d.holotable(false).Open(holotable.AgentTarget{Author: "aviral/" + openTrooper}, "aviral")
	must(t, e)
	if r.Copy != "mission open --actor "+openTrooper || r.Flash != "not in Rex · copied: mission open --actor "+openTrooper || len(d.rex.log) != 0 {
		t.Fatalf("outside Rex nothing changes and the command is copied: %+v %v", r, d.rex.log)
	}
}

func fakeRemote(t *testing.T, ssh string) string {
	t.Helper()
	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	must(t, os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho \"ssh $*\" >> "+calls+"\n"+ssh+"\n"), 0o755))
	must(t, os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\necho \"rex $*\" >> "+calls+"\n"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return calls
}

func TestHolotableOOpensARemoteAgentOnItsMachineAndShowsItHere(t *testing.T) {
	d := newOpenDesk(t)
	d.ledger(t, func(r *mission.Record) { r.State.Attempts[0].Machine = "lab" })
	calls := fakeRemote(t, `echo '{"ok":true,"data":{"actor":"`+openTrooper+`","action":"maximized","session":"session:lab","window":"window:7"}}'`)
	r, e := d.holotable(true).Open(holotable.AgentTarget{Author: "aviral/" + openTrooper}, "aviral")
	must(t, e)
	if r.Flash != openTrooper+" on lab: "+openTrooper+": maximized there" || r.Copy != "" {
		t.Fatalf("the open runs on lab: %+v", r)
	}
	got, _ := os.ReadFile(calls)
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 || lines[0] != "ssh -o BatchMode=yes -o ConnectTimeout=5 lab mission open --actor "+openTrooper+" --json" || lines[1] != "rex -S ssh://lab do session.select session_id=session:lab window_id=window:7" {
		t.Fatalf("ssh opens it there and Rex shows that session here: %q", lines)
	}
}

func TestHolotableOCopiesTheRemoteCommandWhenTheMachineDoesNotAnswer(t *testing.T) {
	d := newOpenDesk(t)
	d.ledger(t, func(r *mission.Record) { r.State.Attempts[0].Machine = "lab" })
	fakeRemote(t, "exit 255")
	r, e := d.holotable(true).Open(holotable.AgentTarget{Author: "aviral/" + openTrooper}, "aviral")
	must(t, e)
	if r.Copy != "ssh lab mission open --actor "+openTrooper || !strings.HasPrefix(r.Flash, openTrooper+" runs on lab · copied: ") {
		t.Fatalf("an unreachable machine leaves the command to run: %+v", r)
	}
}
