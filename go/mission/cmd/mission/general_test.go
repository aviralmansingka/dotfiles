package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func generalCLI(t *testing.T, s *App, argv ...string) (any, error) {
	t.Helper()
	a, e := platform.ParseArgs(argv)
	must(t, e)
	return dispatch(a.At(0), a, s)
}

func TestList(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.addRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	for _, state := range mission.Statuses {
		r, e := s.create(mission.Mission{Repo: "dotfiles", Slug: state, Title: state, Goal: "list", Kind: "research", Steps: []mission.Step{{Title: "Work"}}})
		must(t, e)
		_, e = s.update(r.Handle, func(r *mission.Record) error {
			r.State.Status, r.State.Current, r.State.Sortie = state, "S01", 2
			r.State.Sorties = []mission.Sortie{{Number: 2, Captain: "captain-test", Ended: mission.Now()}}
			r.State.Steps["S01"] = mission.StepState{Status: "pending", Attempts: 2}
			if state == "waiting" {
				r.State.Pending = "C01"
				r.State.Question = "Which branch?"
				r.State.Checkpoints["C01"] = mission.CheckState{Status: "pending"}
			}
			r.State.ClosedAt = mission.Now()
			return nil
		})
		must(t, e)
	}
	r, e := s.create(mission.Mission{Repo: "dotfiles", Slug: "old", Title: "old", Goal: "list", Kind: "research", Steps: []mission.Step{{Title: "Work"}}})
	must(t, e)
	_, e = s.update(r.Handle, func(r *mission.Record) error {
		r.State.Status = "succeeded"
		r.State.ClosedAt = time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
		return nil
	})
	must(t, e)
	v, e := generalCLI(t, s, "list")
	must(t, e)
	b, _ := json.Marshal(v)
	var records []recordView
	must(t, json.Unmarshal(b, &records))
	if len(records) != 8 {
		t.Fatalf("records: %s", b)
	}
	terminal := false
	for _, r := range records {
		finished := r.State.Status == "succeeded" || r.State.Status == "canceled" || r.State.Status == "failed"
		if terminal && !finished {
			t.Fatal("unfinished after finished")
		}
		terminal = terminal || finished
	}
	var text bytes.Buffer
	emitTo(&text, v, nil, true)
	if len(strings.Split(strings.TrimSpace(text.String()), "\n")) != 8 {
		t.Fatalf("one line per mission: %s", text.String())
	}
	for _, want := range []string{"sortie 2/3", "captain-test", "S01", "attempt 2/3", "C01", "question", "failed"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("missing %q: %s", want, text.String())
		}
	}
	env := runCLI(t, "list", "--json", "--vault", s.Repo.VaultPath())
	if !env.OK {
		t.Fatal(env.Error)
	}
	must(t, json.Unmarshal(env.Data, &records))
	if len(records) != 8 {
		t.Fatal(string(env.Data))
	}
}

func TestDefineFreezesMerged(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	for _, status := range []string{"passed", "pending", "failed", "running"} {
		t.Run(status, func(t *testing.T) {
			s, h := fixture(t)
			_, e := s.update(h, func(r *mission.Record) error { r.State.Steps["S02"] = mission.StepState{Status: status}; return nil })
			must(t, e)
			r, e := s.load(h)
			must(t, e)
			r.Mission.Steps[1].Title = "Edited"
			b, e := platform.Markdown(r.Mission, r.Mission.Body)
			must(t, e)
			file := filepath.Join(t.TempDir(), "brief.md")
			must(t, os.WriteFile(file, b, 0600))
			_, e = generalCLI(t, s, "define", h, "--file", file)
			if status == "passed" || status == "running" {
				if e == nil {
					t.Fatal("edited frozen step")
				}
			} else {
				must(t, e)
				r, e = s.load(h)
				must(t, e)
				if r.Mission.Steps[1].Title != "Edited" {
					t.Fatal("not edited")
				}
			}
			_, e = generalCLI(t, s, "create", h, "--file", file)
			if e == nil || !strings.Contains(e.Error(), "define") {
				t.Fatalf("create: %v", e)
			}
		})
	}
	if _, e := platform.ParseArgs([]string{"define", "--reset"}); e == nil {
		t.Fatal("reset remains")
	}
}

func TestAcceptByMission(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	for _, explicit := range []bool{true, false} {
		t.Run(map[bool]string{true: "explicit", false: "inferred"}[explicit], func(t *testing.T) {
			s, h, _, r := pendingFixture(t)
			args := []string{"accept", h}
			if explicit {
				args = append(args, "C01")
			}
			args = append(args, "--note", "Approved")
			_, e := generalCLI(t, s, args...)
			must(t, e)
			got, e := s.load(h)
			must(t, e)
			if got.State.Checkpoints["C01"].Status != "accepted" || got.State.Status != "running" || len(got.State.Decisions) != 1 || got.State.Decisions[0].EvidenceHash != r.State.Checkpoints["C01"].Hash {
				t.Fatalf("accept: %+v", got.State)
			}
		})
	}
	t.Run("two pending", func(t *testing.T) {
		s, h, _, _ := pendingFixture(t)
		_, e := s.update(h, func(r *mission.Record) error {
			r.State.Checkpoints["C02"] = mission.CheckState{Status: "pending"}
			return nil
		})
		must(t, e)
		_, e = generalCLI(t, s, "accept", h, "--note", "Approved")
		wantCode(t, e, "review_ambiguous")
		_, e = generalCLI(t, s, "accept", h, "C01", "--note", "Approved")
		must(t, e)
		r, e := s.load(h)
		must(t, e)
		if r.State.Pending != "C02" || r.State.Status != "waiting" {
			t.Fatalf("lost other checkpoint: %+v", r.State)
		}
	})
	t.Run("changed evidence", func(t *testing.T) {
		s, h, c, before := pendingFixture(t)
		result(t, s, c, "changed\n")
		for range 2 {
			_, e := generalCLI(t, s, "accept", h, "--note", "Approved")
			wantCode(t, e, "evidence_changed")
		}
		r, e := s.load(h)
		must(t, e)
		if r.State.Revision != before.State.Revision || len(r.State.Attempts[0].Verifications) != len(before.State.Attempts[0].Verifications) {
			t.Fatal("accept mutated or reran checks")
		}
	})
	t.Run("changed brief", func(t *testing.T) {
		s, h, _, _ := pendingFixture(t)
		d, e := s.Repo.Dir(h)
		must(t, e)
		p := filepath.Join(d, "mission.md")
		b, e := os.ReadFile(p)
		must(t, e)
		must(t, os.WriteFile(p, append(b, []byte("changed")...), 0600))
		_, e = generalCLI(t, s, "accept", h, "--note", "Approved")
		wantCode(t, e, "brief_changed")
	})
}

func TestCancelSucceededIsNoop(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	s, h := fixture(t)
	before, e := s.update(h, func(r *mission.Record) error { r.State.Status = "succeeded"; return nil })
	must(t, e)
	v, e := generalCLI(t, s, "cancel", h, "--note", "cleanup")
	must(t, e)
	r, e := s.load(h)
	must(t, e)
	if r.State.Revision != before.State.Revision || r.State.Status != "succeeded" {
		t.Fatal("cancel changed succeeded")
	}
	if !strings.Contains(strings.Join(humanLines(v, nil), "\n"), "already succeeded") {
		t.Fatalf("no no-op report: %v", v)
	}
	s, h = fixture(t)
	_, e = generalCLI(t, s, "cancel", h, "--note", "stop")
	must(t, e)
	r, e = s.load(h)
	must(t, e)
	if r.State.Status != "canceled" {
		t.Fatal(r.State.Status)
	}
}

func TestCommanderRefused(t *testing.T) {
	s, h := fixture(t)
	for _, cmd := range []string{"cancel", "accept"} {
		_, e := generalCLI(t, s, cmd, h, "--as", "commander", "--note", "test")
		wantCode(t, e, "forbidden")
		if !strings.Contains(e.Error(), "general") || !strings.Contains(e.Error(), "commander") {
			t.Fatal(e)
		}
	}
	r, e := s.load(h)
	must(t, e)
	b, e := platform.Markdown(r.Mission, r.Mission.Body)
	must(t, e)
	p := filepath.Join(t.TempDir(), "brief.md")
	must(t, os.WriteFile(p, b, 0600))
	_, e = generalCLI(t, s, "define", h, "--file", p, "--as", "commander")
	must(t, e)
}

func TestCrewRefused(t *testing.T) {
	s, h := fixture(t)
	for _, cmd := range []string{"define", "cancel", "accept"} {
		_, e := generalCLI(t, s, cmd, h, "--as", "trooper-test-1", "--note", "test")
		wantCode(t, e, "forbidden")
	}
	for _, cmd := range []string{"help", "list", "steps", "define", "cancel", "accept", "demo", "checks", "repo", "plan", "deploy", "launch", "claim", "complete", "fail", "reopen", "open", "run", "ask", "progress", "hook", "release", "heartbeat", "verify", "workspace", "attach", "whoami", "actors", "channels", "post", "reply", "read", "tail", "wait", "inbox", "holotable", "holo", "ui", "render", "create", "review", "bogus"} {
		env := runCLI(t, "--json", cmd, "--as", "unknown", "--vault", t.TempDir())
		if env.Error.Code != "unknown_actor" {
			t.Errorf("%s: %+v", cmd, env)
		}
	}
	t.Setenv("MISSION_ACTOR", "commander")
	_, e := generalCLI(t, s, "cancel", h, "--note", "test")
	wantCode(t, e, "forbidden")
	_, e = generalCLI(t, s, "cancel", h, "--as", "general", "--note", "test")
	must(t, e)
}

func TestRemovedCommands(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	s, _ := fixture(t)
	for _, cmd := range []string{"ui", "render", "create", "review"} {
		env := runCLI(t, "--json", cmd, "--vault", s.Repo.VaultPath())
		if env.OK || env.Error.Code != "usage" {
			t.Errorf("%s: %+v", cmd, env)
		}
		if cmd == "create" && !strings.Contains(env.Error.Message, "define") {
			t.Fatal(env.Error)
		}
	}
	for _, key := range []string{"REX_SESSION", "REX_BLOCK"} {
		t.Setenv(key, "")
	}
	vault := t.TempDir()
	seeded := runCLI(t, "demo", "--vault", vault, "--json")
	var records []mission.Record
	must(t, json.Unmarshal(seeded.Data, &records))
	states := map[string]string{}
	for _, r := range records {
		states[r.Handle] = r.State.Status
	}
	if len(states) != 3 || states["dotfiles/lifecycle-hooks"] != "waiting" || states["dotfiles/worktree-ownership"] != "running" || states["dotfiles/mission-templates"] != "ready" {
		t.Fatalf("demo states: %v", states)
	}
	opened := runCLI(t, "open", "dotfiles/lifecycle-hooks", "S01", "--vault", vault, "--json")
	var view openView
	must(t, json.Unmarshal(opened.Data, &view))
	if view.Action != "print" || view.Step != "S01" || !strings.Contains(view.Command, "demo-session.jsonl") {
		t.Fatalf("demo open: %+v", view)
	}
	text := captureStdout(t, func() { execute(nil) })
	if !strings.Contains(text, "Crew") || strings.Index(text, "mission list") > strings.Index(text, "Crew") || strings.Contains(text, "mission ui") {
		t.Fatal(text)
	}
	TestHelpListsTheBoardCommands(t)
	TestNoDocMentionsRemovedCommands(t)
}
