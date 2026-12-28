package mission_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

const (
	general   = "general"
	commander = "commander"
	captain   = "captain-lifecycle"
	trooper   = "trooper-lifecycle-1"
	scout     = "scout-lifecycle-2"
	judge     = "judge-lifecycle-3"
)

var allStatuses = []mission.MissionStatus{"ready", "running", "waiting", "parked", "merging", "stopped", "retrying", "succeeded", "failed", "canceled"}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func wantCode(t *testing.T, e error, code string) *mission.DomainError {
	t.Helper()
	d, ok := e.(*mission.DomainError)
	if !ok || d.Code != code {
		t.Fatalf("want error %s, got %v", code, e)
	}
	return d
}

func shape(steps int, labels map[string]string, checkpointAfter ...string) mission.Mission {
	m := mission.Mission{ID: "mission-test", Repo: "dotfiles", Slug: "lifecycle", Title: "Lifecycle", Goal: "Test the lifecycle", Kind: "implementation", Labels: labels}
	for i := 1; i <= steps; i++ {
		m.Steps = append(m.Steps, mission.Step{ID: fmt.Sprintf("S%02d", i), Title: fmt.Sprintf("Step %d", i), Agent: "any", Output: fmt.Sprintf("step-%02d.md", i)})
	}
	for i, after := range checkpointAfter {
		m.Checkpoints = append(m.Checkpoints, mission.Checkpoint{ID: fmt.Sprintf("C%02d", i+1), After: after, Kind: "human", Question: "Accept " + after + "?"})
	}
	return m
}

func fresh(m mission.Mission) mission.Record {
	return mission.Record{Handle: m.Repo + "/" + m.Slug, Mission: m, State: mission.StateFor(m, "sha256:test")}
}

func actorFor(event string) string {
	byRole := map[mission.Role]string{mission.RoleGeneral: general, mission.RoleCommander: commander, mission.RoleCaptain: captain, mission.RoleTrooper: trooper, mission.RoleScout: scout, mission.RoleJudge: judge}
	return byRole[mission.Permissions[mission.ActionFor(event)][0]]
}

func apply(t *testing.T, r mission.Record, moves ...mission.Move) mission.Record {
	t.Helper()
	for _, mv := range moves {
		if mv.At == "" {
			mv.At = "2026-12-09T00:00:00Z"
		}
		s, e := mission.Transition(r, mv, actorFor(mv.Event))
		if e != nil {
			t.Fatalf("%s %s from %s: %v", mv.Event, mv.Step, r.State.Status, e)
		}
		r.State = s
	}
	return r
}

func mv(event string, step ...string) mission.Move {
	m := mission.Move{Event: event, Captain: captain}
	if len(step) > 0 {
		m.Step = step[0]
	}
	return m
}

func snapshot(t *testing.T, r mission.Record) string {
	t.Helper()
	b, e := json.Marshal(r)
	must(t, e)
	return string(b)
}

func TestMissionStates(t *testing.T) {
	one := shape(1, nil)
	two := shape(2, nil)
	gated := shape(2, nil, "S01")
	lastGated := shape(1, nil, "S01")
	short := shape(1, map[string]string{"attempts": "1"})
	shortest := shape(1, map[string]string{"attempts": "1", "sorties": "1"})
	started := func(m mission.Mission) mission.Record { return apply(t, fresh(m), mv("start")) }
	parked := func() mission.Record {
		return apply(t, started(one), mission.Move{Event: "park", Target: "dotfiles/other", Note: "wait for other"})
	}
	asking := func() mission.Record {
		return apply(t, started(one), mission.Move{Event: "question", Note: "Which base?"})
	}
	lands := mission.Move{Event: "complete", Step: "S01", Lands: true}
	merging := func() mission.Record { return apply(t, started(one), mv("claim", "S01"), lands) }
	asked := func() mission.Record {
		return apply(t, merging(), mission.Move{Event: "question", Note: "Who merges it?"})
	}
	held := func() mission.Record {
		return apply(t, merging(), mission.Move{Event: "park", Target: "dotfiles/other", Note: "wait for other"})
	}
	reviewing := func(m mission.Mission) mission.Record {
		return apply(t, started(m), mv("claim", "S01"), mv("complete", "S01"))
	}
	apart := branching(map[string]mission.Needs{"S02": {}}, 2, "S01", "S02")
	setups := map[string]func() (mission.Record, mission.Move){
		"waiting claim running": func() (mission.Record, mission.Move) { return reviewing(apart), mv("claim", "S02") },
		"running accept running": func() (mission.Record, mission.Move) {
			return apply(t, reviewing(apart), mv("claim", "S02")), mv("accept")
		},
		"running fail waiting": func() (mission.Record, mission.Move) {
			return apply(t, reviewing(apart), mv("claim", "S02")), mv("fail", "S02")
		},
		"waiting accept waiting": func() (mission.Record, mission.Move) {
			return apply(t, reviewing(apart), mv("claim", "S02"), mv("complete", "S02")), mv("accept")
		},
		"ready start running":           func() (mission.Record, mission.Move) { return fresh(one), mv("start") },
		"ready start_delegated running": func() (mission.Record, mission.Move) { return fresh(one), mv("start_delegated") },
		"running claim running":         func() (mission.Record, mission.Move) { return started(one), mv("claim", "S01") },
		"running complete waiting": func() (mission.Record, mission.Move) {
			return apply(t, started(gated), mv("claim", "S01")), mv("complete", "S01")
		},
		"running complete running": func() (mission.Record, mission.Move) {
			return apply(t, started(two), mv("claim", "S01")), mv("complete", "S01")
		},
		"running complete succeeded": func() (mission.Record, mission.Move) {
			return apply(t, started(one), mv("claim", "S01")), mv("complete", "S01")
		},
		"running complete merging": func() (mission.Record, mission.Move) {
			return apply(t, started(one), mv("claim", "S01")), lands
		},
		"waiting accept merging": func() (mission.Record, mission.Move) {
			return reviewing(lastGated), mission.Move{Event: "accept", Lands: true}
		},
		"merging question waiting": func() (mission.Record, mission.Move) {
			return merging(), mission.Move{Event: "question", Note: "Who merges it?"}
		},
		"waiting answer merging": func() (mission.Record, mission.Move) { return asked(), mv("answer") },
		"waiting fix running":    func() (mission.Record, mission.Move) { return asked(), mv("fix") },
		"running answer running": func() (mission.Record, mission.Move) {
			r := apply(t, asked(), mv("fix"))
			r.Mission = two
			return r, mv("answer")
		},
		"merging fix running":     func() (mission.Record, mission.Move) { return merging(), mv("fix") },
		"merging merge succeeded": func() (mission.Record, mission.Move) { return merging(), mv("merge") },
		"waiting merge succeeded": func() (mission.Record, mission.Move) { return asked(), mv("merge") },
		"parked merge succeeded":  func() (mission.Record, mission.Move) { return held(), mv("merge") },
		"merging park parked": func() (mission.Record, mission.Move) {
			return merging(), mission.Move{Event: "park", Target: "dotfiles/other", Note: "wait for other"}
		},
		"parked unpark merging":   func() (mission.Record, mission.Move) { return held(), mv("unpark") },
		"merging stop stopped":    func() (mission.Record, mission.Move) { return merging(), mv("stop") },
		"stopped resume merging":  func() (mission.Record, mission.Move) { return apply(t, merging(), mv("stop")), mv("resume") },
		"canceled reopen merging": func() (mission.Record, mission.Move) { return apply(t, merging(), mv("cancel")), mv("reopen") },
		"merging cancel canceled": func() (mission.Record, mission.Move) { return merging(), mv("cancel") },
		"running fail running": func() (mission.Record, mission.Move) {
			return apply(t, started(one), mv("claim", "S01")), mv("fail", "S01")
		},
		"running fail retrying": func() (mission.Record, mission.Move) {
			return apply(t, started(short), mv("claim", "S01")), mv("fail", "S01")
		},
		"running fail failed": func() (mission.Record, mission.Move) {
			return apply(t, started(shortest), mv("claim", "S01")), mv("fail", "S01")
		},
		"running question waiting": func() (mission.Record, mission.Move) {
			return started(one), mission.Move{Event: "question", Note: "Which base?"}
		},
		"waiting answer running":   func() (mission.Record, mission.Move) { return asking(), mv("answer") },
		"waiting accept running":   func() (mission.Record, mission.Move) { return reviewing(gated), mv("accept") },
		"waiting accept succeeded": func() (mission.Record, mission.Move) { return reviewing(lastGated), mv("accept") },
		"waiting retry running":    func() (mission.Record, mission.Move) { return reviewing(gated), mv("retry", "S01") },
		"running retry running": func() (mission.Record, mission.Move) {
			return apply(t, started(one), mv("claim", "S01"), mv("fail", "S01")), mv("retry", "S01")
		},
		"running park parked": func() (mission.Record, mission.Move) {
			return started(one), mission.Move{Event: "park", Target: "dotfiles/other", Note: "wait for other"}
		},
		"waiting park parked": func() (mission.Record, mission.Move) {
			r, a := claimed(t, started(one), "S01")
			r.State.RecordProgress(a, mission.Progress{ID: "p1", Status: mission.ProgressBlocked, Summary: "blocked", Blocker: "waits for other"}, "trooper-x-1", nil)
			return r, mission.Move{Event: "park", Target: "dotfiles/other", Note: "wait for other"}
		},
		"parked unpark running":  func() (mission.Record, mission.Move) { return parked(), mv("unpark") },
		"running stop stopped":   func() (mission.Record, mission.Move) { return started(one), mv("stop") },
		"waiting stop stopped":   func() (mission.Record, mission.Move) { return asking(), mv("stop") },
		"parked stop stopped":    func() (mission.Record, mission.Move) { return parked(), mv("stop") },
		"stopped resume running": func() (mission.Record, mission.Move) { return apply(t, started(one), mv("stop")), mv("resume") },
		"stopped resume waiting": func() (mission.Record, mission.Move) { return apply(t, asking(), mv("stop")), mv("resume") },
		"stopped resume parked":  func() (mission.Record, mission.Move) { return apply(t, parked(), mv("stop")), mv("resume") },
		"retrying seat running": func() (mission.Record, mission.Move) {
			return apply(t, started(short), mv("claim", "S01"), mv("fail", "S01")), mv("seat")
		},
		"failed reopen running": func() (mission.Record, mission.Move) {
			return apply(t, started(shortest), mv("claim", "S01"), mv("fail", "S01")), mv("reopen")
		},
		"canceled reopen running": func() (mission.Record, mission.Move) { return apply(t, started(one), mv("cancel")), mv("reopen") },
		"ready cancel canceled":   func() (mission.Record, mission.Move) { return fresh(one), mv("cancel") },
		"running cancel canceled": func() (mission.Record, mission.Move) { return started(one), mv("cancel") },
		"waiting cancel canceled": func() (mission.Record, mission.Move) { return asking(), mv("cancel") },
		"parked cancel canceled":  func() (mission.Record, mission.Move) { return parked(), mv("cancel") },
		"stopped cancel canceled": func() (mission.Record, mission.Move) { return apply(t, started(one), mv("stop")), mv("cancel") },
		"retrying cancel canceled": func() (mission.Record, mission.Move) {
			return apply(t, started(short), mv("claim", "S01"), mv("fail", "S01")), mv("cancel")
		},
	}
	for _, from := range []string{"ready", "running", "waiting", "parked", "merging", "stopped", "retrying"} {
		cancel := setups[from+" cancel canceled"]
		setups[from+" close succeeded"] = func() (mission.Record, mission.Move) {
			r, _ := cancel()
			return r, mv("close")
		}
	}
	inStatus := map[mission.MissionStatus]mission.Record{}
	seen := map[string]bool{}
	for _, row := range mission.Transitions {
		key := string(row.From) + " " + row.Event + " " + string(row.To)
		if row.When == "" {
			t.Errorf("row %s does not say when it applies", key)
		}
		setup, ok := setups[key]
		if !ok {
			t.Errorf("no walk for table row %s", key)
			continue
		}
		seen[key] = true
		r, move := setup()
		if r.State.Status != row.From {
			t.Fatalf("%s: setup is %s, not %s", key, r.State.Status, row.From)
		}
		before := snapshot(t, r)
		s, e := mission.Transition(r, move, actorFor(row.Event))
		if e != nil {
			t.Fatalf("%s refused: %v", key, e)
		}
		if s.Status != row.To {
			t.Fatalf("%s went to %s", key, s.Status)
		}
		if snapshot(t, r) != before {
			t.Fatalf("%s changed its input record", key)
		}
		inStatus[row.From] = r
		inStatus[row.To] = mission.Record{Handle: r.Handle, Mission: r.Mission, State: s}
	}
	for key := range setups {
		if !seen[key] {
			t.Errorf("walk %s is not a row of the table", key)
		}
	}
	for _, status := range allStatuses {
		if !slices.Contains(mission.Statuses, status) {
			t.Errorf("status %s missing from mission.Statuses", status)
		}
	}
	if len(mission.Statuses) != len(allStatuses) {
		t.Errorf("statuses are %v, want exactly %v", mission.Statuses, allStatuses)
	}
	inTable := map[string]bool{}
	for _, row := range mission.Transitions {
		inTable[string(row.From)+" "+row.Event] = true
	}
	refused := 0
	for _, status := range allStatuses {
		r, ok := inStatus[status]
		if !ok {
			t.Fatalf("no walk reaches %s", status)
		}
		for _, event := range mission.Events {
			if inTable[string(status)+" "+event] {
				continue
			}
			before := snapshot(t, r)
			_, e := mission.Transition(r, mission.Move{Event: event, Step: "S01"}, actorFor(event))
			d := wantCode(t, e, "invalid_move")
			who := mission.Who(mission.ActionFor(event))
			if !strings.Contains(d.Message, who) || !strings.Contains(d.Message, string(status)) {
				t.Fatalf("%s from %s refused without naming who may (%s): %s", event, status, who, d.Message)
			}
			if snapshot(t, r) != before {
				t.Fatalf("refused %s from %s changed its input", event, status)
			}
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("no move outside the table was tried")
	}
	_, e := mission.Transition(fresh(one), mission.Move{Event: "revise"}, general)
	wantCode(t, e, "invalid_move")
}

func sortiesUsed(s mission.State) int {
	n := 0
	for i := len(s.Sorties) - 1; i >= 0; i-- {
		n++
		if s.Sorties[i].How != mission.SortieAutomatic {
			break
		}
	}
	return n
}

func TestStateInvariants(t *testing.T) {
	actors := []string{general, "", commander, captain, trooper, scout, judge, "nobody"}
	reached := map[mission.MissionStatus]bool{}
	events := 0
	for seed := int64(1); seed <= 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		steps := 1 + rng.Intn(3)
		var after []string
		for i := 1; i <= steps; i++ {
			if rng.Intn(2) == 0 {
				after = append(after, fmt.Sprintf("S%02d", i))
			}
		}
		m := shape(steps, map[string]string{"attempts": fmt.Sprint(1 + rng.Intn(3)), "sorties": fmt.Sprint(1 + rng.Intn(3))}, after...)
		if last := &m.Steps[steps-1]; rng.Intn(2) == 0 {
			last.Needs = mission.Needs{}
		}
		if rng.Intn(2) == 0 {
			m.Steps[0].Labels = map[string]string{"attempts": fmt.Sprint(1 + rng.Intn(4))}
		}
		r := fresh(m)
		for i := 0; i < 250; i++ {
			events++
			if r.State.Status == "succeeded" && rng.Intn(10) == 0 {
				r = fresh(m)
			}
			event := mission.Events[rng.Intn(len(mission.Events))]
			if rng.Intn(2) == 0 {
				event = []string{"claim", "complete", "fail"}[rng.Intn(3)]
			}
			move := mission.Move{Event: event, Step: m.Steps[rng.Intn(len(m.Steps))].ID, Scratch: rng.Intn(2) == 0, Lands: rng.Intn(2) == 0, Captain: captain, Note: "note", Target: "dotfiles/other", At: time.Unix(int64(i), 0).UTC().Format(time.RFC3339)}
			actor := actorFor(move.Event)
			if rng.Intn(5) == 0 {
				actor = actors[rng.Intn(len(actors))]
			}
			before := snapshot(t, r)
			s, e := mission.Transition(r, move, actor)
			if snapshot(t, r) != before {
				t.Fatalf("seed %d event %d: Transition changed its input", seed, i)
			}
			if e != nil {
				if _, ok := e.(*mission.DomainError); !ok {
					t.Fatalf("seed %d: %s refused without a domain error: %v", seed, move.Event, e)
				}
				continue
			}
			prev := r.State
			where := fmt.Sprintf("seed %d event %d %s %s by %q: %s -> %s", seed, i, move.Event, move.Step, actor, prev.Status, s.Status)
			reached[s.Status] = true
			for _, st := range m.Steps {
				if used := s.Steps[st.ID].Attempts; used > m.AttemptBudget(st.ID) {
					t.Fatalf("%s: %s used %d attempts of %d", where, st.ID, used, m.AttemptBudget(st.ID))
				}
			}
			if used := sortiesUsed(s); used > m.SortieBudget() {
				t.Fatalf("%s: %d sorties of %d", where, used, m.SortieBudget())
			}
			if s.Status == "succeeded" && move.Event != "close" {
				for _, st := range m.Steps {
					if s.Steps[st.ID].Status != "passed" {
						t.Fatalf("%s: succeeded with %s %s", where, st.ID, s.Steps[st.ID].Status)
					}
				}
				for id, cp := range s.Checkpoints {
					if cp.Status != "accepted" {
						t.Fatalf("%s: succeeded with %s %s", where, id, cp.Status)
					}
				}
			}
			if slices.Contains([]mission.MissionStatus{"succeeded", "failed", "canceled"}, prev.Status) && move.Event != "reopen" {
				t.Fatalf("%s: a finished mission moved without reopen", where)
			}
			if s.Sortie < prev.Sortie {
				t.Fatalf("%s: sortie fell from %d to %d", where, prev.Sortie, s.Sortie)
			}
			open := 0
			for j, so := range s.Sorties {
				if so.Number != j+1 {
					t.Fatalf("%s: sortie %d numbered %d", where, j+1, so.Number)
				}
				if so.Outcome == "" {
					open++
				}
			}
			if open > 1 {
				t.Fatalf("%s: %d sorties running", where, open)
			}
			if len(s.Sorties) > 0 && s.Sorties[len(s.Sorties)-1].Number != s.Sortie {
				t.Fatalf("%s: current sortie %d is not the last one listed", where, s.Sortie)
			}
			r.State = s
		}
	}
	if events < 2000 {
		t.Fatalf("only %d events", events)
	}
	for _, status := range allStatuses {
		if status != "ready" && !reached[status] {
			t.Errorf("random walks never reached %s", status)
		}
	}
}

func TestAttemptsAndSorties(t *testing.T) {
	m := shape(2, nil)
	if m.AttemptBudget("S01") != 3 || m.SortieBudget() != 3 {
		t.Fatalf("default budgets are %d attempts and %d sorties", m.AttemptBudget("S01"), m.SortieBudget())
	}
	r := apply(t, fresh(m), mv("start"))
	if r.State.Sortie != 1 || len(r.State.Sorties) != 1 || r.State.Sorties[0].How != mission.SortieStart || r.State.Sorties[0].Branch != "mission/lifecycle" {
		t.Fatalf("start did not open sortie 1: %+v", r.State.Sorties)
	}
	failSortie := func(n int) {
		t.Helper()
		for i := 1; i <= 3; i++ {
			r = apply(t, r, mission.Move{Event: "claim", Step: "S01", Base: fmt.Sprintf("base-%d-%d", n, i)}, mv("fail", "S01"))
			if ss := r.State.Steps["S01"]; ss.Attempts != i || ss.Base != fmt.Sprintf("base-%d-%d", n, i) {
				t.Fatalf("sortie %d failure %d: step state %+v", n, i, ss)
			}
			if i < 3 && r.State.Status != "running" {
				t.Fatalf("sortie %d failure %d ended the sortie: %s", n, i, r.State.Status)
			}
		}
		last := r.State.Sorties[len(r.State.Sorties)-1]
		if last.Number != n || last.Outcome != "failed" || last.Ended == "" {
			t.Fatalf("third failure did not end sortie %d: %+v", n, last)
		}
	}
	failSortie(1)
	if r.State.Status != "retrying" {
		t.Fatalf("third failure left the mission %s", r.State.Status)
	}
	_, e := mission.Transition(r, mv("claim", "S01"), trooper)
	wantCode(t, e, "invalid_move")
	r = apply(t, r, mission.Move{Event: "seat", Captain: "captain-lifecycle"})
	if r.State.Status != "running" || r.State.Sortie != 2 || r.State.Steps["S01"].Attempts != 0 || r.State.Steps["S01"].Status != "pending" {
		t.Fatalf("seat did not start sortie 2 with fresh attempts: %+v", r.State)
	}
	if so := r.State.Sorties[1]; so.How != mission.SortieAutomatic || so.Captain != "captain-lifecycle" || so.Branch != "mission/lifecycle" {
		t.Fatalf("sortie 2: %+v", so)
	}
	failSortie(2)
	r = apply(t, r, mv("seat"))
	failSortie(3)
	if r.State.Status != "failed" || len(r.State.Sorties) != 3 {
		t.Fatalf("three sorties left the mission %s with %d sorties", r.State.Status, len(r.State.Sorties))
	}
	_, e = mission.Transition(r, mv("seat"), captain)
	wantCode(t, e, "invalid_move")

	r = apply(t, r, mv("reopen"))
	if r.State.Status != "running" || r.State.Sortie != 4 || r.State.Sorties[3].How != mission.SortieReopenCurrent || r.State.Steps["S01"].Attempts != 0 {
		t.Fatalf("reopen did not reset attempts: %+v", r.State)
	}
	failSortie(4)
	if r.State.Status != "retrying" {
		t.Fatalf("reopen did not reset the sortie budget: %s", r.State.Status)
	}
	r = apply(t, r, mv("seat"))
	failSortie(5)
	r = apply(t, r, mv("seat"))
	failSortie(6)
	if r.State.Status != "failed" {
		t.Fatalf("three sorties after a reopen left the mission %s", r.State.Status)
	}
	r = apply(t, r, mission.Move{Event: "reopen", Scratch: true})
	if so := r.State.Sorties[6]; so.How != mission.SortieReopenScratch || so.Branch != "mission/lifecycle-sortie-7" {
		t.Fatalf("scratch reopen: %+v", so)
	}

	merged := apply(t, fresh(m), mv("start"), mv("claim", "S01"), mv("complete", "S01"), mv("cancel"))
	current := apply(t, merged, mv("reopen"))
	if current.State.Steps["S01"].Status != "passed" || current.State.Steps["S02"].Status != "pending" {
		t.Fatalf("reopen current lost merged work: %+v", current.State.Steps)
	}
	scratch := apply(t, merged, mission.Move{Event: "reopen", Scratch: true})
	if scratch.State.Steps["S01"].Status != "pending" || scratch.State.Steps["S01"].Attempts != 0 {
		t.Fatalf("scratch reopen kept merged work: %+v", scratch.State.Steps)
	}

	labelled := shape(2, map[string]string{"attempts": "2"})
	labelled.Steps[1].Labels = map[string]string{"attempts": "1"}
	if labelled.AttemptBudget("S01") != 2 || labelled.AttemptBudget("S02") != 1 {
		t.Fatalf("attempt labels: S01 %d, S02 %d", labelled.AttemptBudget("S01"), labelled.AttemptBudget("S02"))
	}
	r = apply(t, fresh(labelled), mv("start"), mv("claim", "S01"), mv("complete", "S01"), mv("claim", "S02"), mv("fail", "S02"))
	if r.State.Status != "retrying" {
		t.Fatalf("step attempts label 1 did not end the sortie on the first failure: %s", r.State.Status)
	}
	if a := (mission.Attempt{Sortie: 2}); a.Sortie != 2 {
		t.Fatal("attempt does not record its sortie")
	}
}

const legacyMission = `---
id: mission-0123456789abcdef01234567
schema_version: 1
repo: dotfiles
slug: %s
title: Legacy mission
goal: Load an old ledger
kind: implementation
created: "2026-11-01T10:00:00.000000Z"
steps:
    - id: S01
      title: First
      agent: any
      output: step-01.md
      checks:
        - nonempty-artifact
    - id: S02
      title: Second
      agent: any
      output: step-02.md
      checks:
        - nonempty-artifact
checkpoints:
    - id: C01
      after: S01
      kind: human
      question: Is the first step right?
---

# Legacy mission
`

const legacyState = `---
schema_version: 1
mission: mission-0123456789abcdef01234567
revision: 7
spec_hash: sha256:0000000000000000000000000000000000000000000000000000000000000000
status: %s
%s
steps:
    S01:
        status: %s
        last_attempt: attempt-aaaaaaaaaaaaaaaaaaaaaaaa
    S02:
        status: %s
checkpoints:
    C01:
        status: %s
attempts: []
---

# Legacy mission
`

func TestLegacyLedgerStates(t *testing.T) {
	s, e := vaultfs.Open(t.TempDir())
	must(t, e)
	cases := []struct{ slug, old, extra, s1, s2, c1, want string }{
		{"old-ready", "ready", "", "pending", "pending", "not_reached", "ready"},
		{"old-running", "running", "current_step: S01\nactive_attempt: attempt-aaaaaaaaaaaaaaaaaaaaaaaa", "running", "pending", "not_reached", "running"},
		{"old-waiting", "waiting", "current_step: S01", "pending", "pending", "not_reached", "waiting"},
		{"old-review", "review", "current_step: S01\npending_checkpoint: C01", "passed", "pending", "pending", "waiting"},
		{"old-failed", "failed", "current_step: S01", "failed", "pending", "not_reached", "failed"},
		{"old-done", "done", "", "passed", "passed", "accepted", "succeeded"},
		{"old-closed-passed", "closed", "closed_at: \"2026-11-02T10:00:00Z\"\nclose_note: Shipped", "passed", "passed", "accepted", "succeeded"},
		{"old-closed-open", "closed", "closed_at: \"2026-11-02T10:00:00Z\"\nclose_note: Abandoned", "passed", "pending", "accepted", "canceled"},
	}
	for _, c := range cases {
		t.Run(c.slug, func(t *testing.T) {
			h := "dotfiles/" + c.slug
			d, e := s.Dir(h)
			must(t, e)
			must(t, os.MkdirAll(d, 0700))
			must(t, os.WriteFile(filepath.Join(d, "mission.md"), []byte(fmt.Sprintf(legacyMission, c.slug)), 0600))
			must(t, os.WriteFile(filepath.Join(d, "state.md"), []byte(fmt.Sprintf(legacyState, c.old, c.extra, c.s1, c.s2, c.c1)), 0600))
			r, e := s.Read(h)
			must(t, e)
			if string(r.State.Status) != c.want {
				t.Fatalf("%s loaded as %s, want %s", c.old, r.State.Status, c.want)
			}
			if c.want != "ready" && (r.State.Sortie != 1 || len(r.State.Sorties) != 1) {
				t.Fatalf("a started legacy ledger has no sortie 1: %+v", r.State.Sorties)
			}
			d2, e := missions.Encode(r)
			must(t, e)
			again, e := missions.Decode(d2)
			must(t, e)
			if string(again.State.Status) != c.want || again.State.Sortie != r.State.Sortie {
				t.Fatalf("the bus copy is %s, want %s", again.State.Status, c.want)
			}
		})
	}
}

func TestPermissions(t *testing.T) {
	want := map[mission.Action][]mission.Role{
		"define":           {mission.RoleGeneral, mission.RoleCommander},
		"edit":             {mission.RoleGeneral, mission.RoleCommander},
		"start":            {mission.RoleGeneral},
		"start_delegated":  {mission.RoleCommander},
		"answer_delegated": {mission.RoleCommander},
		"accept_delegated": {mission.RoleCommander},
		"retry_delegated":  {mission.RoleCommander},
		"stop_delegated":   {mission.RoleCommander},
		"resume_delegated": {mission.RoleCommander},
		"reopen_delegated": {mission.RoleCommander},
		"unpark_delegated": {mission.RoleCommander},
		"cancel_delegated": {mission.RoleCommander},
		"park":             {mission.RoleGeneral, mission.RoleCaptain},
		"unpark":           {mission.RoleGeneral, mission.RoleCaptain},
		"fix":              {mission.RoleCaptain},
		"stop":             {mission.RoleGeneral},
		"resume":           {mission.RoleGeneral},
		"reopen":           {mission.RoleGeneral},
		"cancel":           {mission.RoleGeneral},
		"close":            {mission.RoleGeneral},
		"accept":           {mission.RoleGeneral},
		"answer":           {mission.RoleGeneral},
		"revive":           {mission.RoleGeneral},
		"import":           {mission.RoleGeneral},
		"retry":            {mission.RoleGeneral, mission.RoleCommander, mission.RoleCaptain},
		"pr":               {mission.RoleGeneral, mission.RoleCommander, mission.RoleCaptain},
		"claim":            {mission.RoleCaptain, mission.RoleTrooper},
		"complete":         {mission.RoleCaptain, mission.RoleTrooper, mission.RoleScout, mission.RoleJudge},
		"fail":             {mission.RoleCaptain, mission.RoleTrooper, mission.RoleScout, mission.RoleJudge},
		"post":             {mission.RoleCaptain, mission.RoleTrooper, mission.RoleScout, mission.RoleJudge},
	}
	if len(mission.Permissions) != len(want) {
		t.Fatalf("permission table has %d actions, want %d", len(mission.Permissions), len(want))
	}
	actors := map[string]mission.Role{general: mission.RoleGeneral, "": mission.RoleGeneral, commander: mission.RoleCommander, captain: mission.RoleCaptain, trooper: mission.RoleTrooper, scout: mission.RoleScout, judge: mission.RoleJudge, "trooper-board-cli-12": mission.RoleTrooper}
	for actor, role := range actors {
		got, e := mission.RoleOf(actor)
		if e != nil || got != role {
			t.Fatalf("RoleOf(%q) = %s, %v; want %s", actor, got, e, role)
		}
		for action, roles := range want {
			e := mission.Allow(actor, action)
			if slices.Contains(roles, role) {
				must(t, e)
				continue
			}
			d := wantCode(t, e, "forbidden")
			if !strings.Contains(d.Message, mission.Who(action)) {
				t.Fatalf("%s %s refused without naming who may: %s", actor, action, d.Message)
			}
		}
	}
	unknown := []string{"nobody", "captain", "trooper-lifecycle", "trooper-x-1", "Captain-lifecycle", "scout-lifecycle-n", "generals", "codex"}
	for _, actor := range unknown {
		if _, e := mission.RoleOf(actor); e == nil {
			t.Fatalf("RoleOf(%q) accepted", actor)
		}
		for action := range want {
			wantCode(t, mission.Allow(actor, action), "unknown_actor")
		}
		for _, event := range mission.Events {
			_, e := mission.Transition(fresh(shape(1, nil)), mission.Move{Event: event, Step: "S01"}, actor)
			wantCode(t, e, "unknown_actor")
		}
	}
	_, e := mission.Transition(fresh(shape(1, nil)), mv("start"), commander)
	if d := wantCode(t, e, "forbidden"); !strings.Contains(d.Message, "general") {
		t.Fatalf("commander start refused without naming the general: %s", d.Message)
	}
	for _, action := range []mission.Action{"start", "stop", "resume", "reopen", "cancel", "accept", "revive", "close", "answer", "import"} {
		wantCode(t, mission.Allow(commander, action), "forbidden")
	}
	must(t, mission.Allow(commander, "start_delegated"))
	d := mv("start_delegated")
	d.Request = 41
	st, e := mission.Transition(fresh(shape(1, nil)), d, commander)
	must(t, e)
	if st.Status != mission.StatusRunning || len(st.Sorties) != 1 || st.Sorties[0].Request != 41 {
		t.Fatalf("delegated start records the request: %+v", st.Sorties)
	}
	_, e = mission.Transition(fresh(shape(1, nil)), mv("start_delegated"), general)
	wantCode(t, e, "forbidden")
}

func TestLabels(t *testing.T) {
	defaults := shape(2, nil)
	if defaults.AttemptBudget("S01") != 3 || defaults.SortieBudget() != 3 || defaults.UpdateEvery() != 5*time.Minute {
		t.Fatalf("defaults: %d attempts, %d sorties, every %s", defaults.AttemptBudget("S01"), defaults.SortieBudget(), defaults.UpdateEvery())
	}

	files, e := statefs.Open(t.TempDir())
	must(t, e)
	rt := missionstest.NewFake()
	s := &missionstore.Store{Files: files, Format: files, Edits: files, Runtime: rt, Queue: rt, Registry: rt}
	_, e = s.AddRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	m := shape(2, map[string]string{"captain_harness": "pi", "captain_model": "opus", "attempts": "2", "sorties": "4", "update_every": "10m"})
	m.Steps[0].Labels = map[string]string{"harness": "claude", "model": "opus", "attempts": "5"}
	m.Steps[1].Labels = map[string]string{"harness": "pi", "model": "astra"}
	must(t, mission.Validate(m))
	_, e = s.CreateQueued(m, nil)
	must(t, e)
	r, e := s.Read("dotfiles/lifecycle")
	must(t, e)
	if fmt.Sprint(r.Mission.Labels) != fmt.Sprint(m.Labels) || fmt.Sprint(r.Mission.Steps[0].Labels) != fmt.Sprint(m.Steps[0].Labels) || fmt.Sprint(r.Mission.Steps[1].Labels) != fmt.Sprint(m.Steps[1].Labels) {
		t.Fatalf("labels lost on reload: %v %v %v", r.Mission.Labels, r.Mission.Steps[0].Labels, r.Mission.Steps[1].Labels)
	}
	if r.Mission.AttemptBudget("S01") != 5 || r.Mission.AttemptBudget("S02") != 2 || r.Mission.SortieBudget() != 4 || r.Mission.UpdateEvery() != 10*time.Minute {
		t.Fatal("reloaded labels do not set the budgets")
	}
	b, e := json.Marshal(r)
	must(t, e)
	if !strings.Contains(string(b), `"captain_model":"opus"`) || !strings.Contains(string(b), `"model":"astra"`) {
		t.Fatalf("record does not show labels: %s", b)
	}

	var brief mission.Mission
	must(t, yaml.Unmarshal([]byte("labels: [attempts=4, captain_model=opus]\nsteps:\n  - title: One\n    labels:\n      harness: claude\n"), &brief))
	if brief.Labels["attempts"] != "4" || brief.Labels["captain_model"] != "opus" || brief.Steps[0].Labels["harness"] != "claude" {
		t.Fatalf("brief labels not parsed: %v %v", brief.Labels, brief.Steps[0].Labels)
	}

	refused := []struct {
		name   string
		labels func(*mission.Mission)
		hint   string
	}{
		{"step vim", func(m *mission.Mission) { m.Steps[0].Labels = map[string]string{"harness": "vim"} }, "agy"},
		{"captain agy", func(m *mission.Mission) { m.Labels = map[string]string{"captain_harness": "agy"} }, "trooper"},
		{"captain codex", func(m *mission.Mission) { m.Labels = map[string]string{"captain_harness": "codex"} }, "trooper"},
		{"captain claude", func(m *mission.Mission) { m.Labels = map[string]string{"captain_harness": "claude"} }, "trooper"},
		{"zero attempts", func(m *mission.Mission) { m.Labels = map[string]string{"attempts": "0"} }, "attempts"},
		{"word sorties", func(m *mission.Mission) { m.Labels = map[string]string{"sorties": "many"} }, "sorties"},
		{"bad cadence", func(m *mission.Mission) { m.Labels = map[string]string{"update_every": "often"} }, "update_every"},
		{"step zero attempts", func(m *mission.Mission) { m.Steps[1].Labels = map[string]string{"attempts": "0"} }, "attempts"},
	}
	for _, c := range refused {
		bad := shape(2, nil)
		c.labels(&bad)
		e := mission.Validate(bad)
		if d := wantCode(t, e, "invalid_label"); !strings.Contains(d.Message, c.hint) {
			t.Fatalf("%s refused without %q: %s", c.name, c.hint, d.Message)
		}
	}
	for _, role := range []mission.Role{mission.RoleGeneral, mission.RoleCommander, mission.RoleCaptain, mission.RoleTrooper, mission.RoleScout, mission.RoleJudge} {
		must(t, mission.CheckHarness(role, "pi"))
		for _, h := range []string{"claude", "codex", "agy"} {
			if e := mission.CheckHarness(role, h); (e == nil) != (role == mission.RoleTrooper) {
				t.Fatalf("%s on %s: %v", h, role, e)
			}
		}
		wantCode(t, mission.CheckHarness(role, "vim"), "invalid_label")
	}
}

func TestDeprecatedFields(t *testing.T) {
	var brief mission.Mission
	must(t, yaml.Unmarshal([]byte("title: Old\nsteps:\n  - title: One\n    agent: claude\n    output: notes.md\n  - title: Two\n    agent: any\n  - title: Three\n"), &brief))
	if brief.Steps[0].Agent != "claude" || brief.Steps[0].Output != "notes.md" {
		t.Fatalf("deprecated fields did not load: %+v", brief.Steps[0])
	}
	warnings := mission.DeprecationWarnings(brief)
	if len(warnings) != 2 {
		t.Fatalf("want an agent and an output warning, got %q", warnings)
	}
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{"S01", "agent", "labels harness and model", "output", "briefing"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("warnings do not mention %q: %q", want, warnings)
		}
	}
	if strings.Contains(joined, "S02") || strings.Contains(joined, "S03") {
		t.Fatalf("agent any or no fields warned: %q", warnings)
	}

	s, e := vaultfs.Open(t.TempDir())
	must(t, e)
	d, e := s.Dir("dotfiles/old-fields")
	must(t, e)
	must(t, os.MkdirAll(d, 0700))
	old := strings.Replace(fmt.Sprintf(legacyMission, "old-fields"), "agent: any\n      output: step-01.md", "agent: claude\n      output: notes.md", 1)
	must(t, os.WriteFile(filepath.Join(d, "mission.md"), []byte(old), 0600))
	must(t, os.WriteFile(filepath.Join(d, "state.md"), []byte(fmt.Sprintf(legacyState, "ready", "", "pending", "pending", "not_reached")), 0600))
	r, e := s.Read("dotfiles/old-fields")
	must(t, e)
	if r.Mission.Steps[0].Agent != "claude" || r.Mission.Steps[0].Output != "notes.md" {
		t.Fatalf("deprecated fields lost on load: %+v", r.Mission.Steps[0])
	}
	if len(mission.DeprecationWarnings(r.Mission)) == 0 {
		t.Fatal("a loaded ledger with deprecated fields gives no warning")
	}
}
