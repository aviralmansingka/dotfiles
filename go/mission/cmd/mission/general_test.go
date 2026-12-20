package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/domain/mission"
)

func generalCLI(t *testing.T, s *app, argv ...string) (any, error) {
	t.Helper()
	a, e := parseArgs(argv)
	must(t, e)
	return dispatch(a.At(0), a, s)
}

func TestList(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.Store.AddRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	type example struct {
		status               mission.MissionStatus
		current, captain     string
		sortie, attempts     int
		labels, stepLabels   mission.Labels
		checkpoint, question string
		closedAgo            time.Duration
		line                 string
	}
	cases := map[string]example{
		"queued": {status: "ready", line: "ready · sortie 0/3 · captain - · S01 attempt 0/3"},
		"compile": {status: "running", current: "S02", captain: "captain-compile", sortie: 2, attempts: 3,
			labels: mission.Labels{"sorties": "5", "attempts": "4"}, stepLabels: mission.Labels{"attempts": "6"},
			line: "running · sortie 2/5 · captain captain-compile · S02 attempt 3/6"},
		"layout": {status: "waiting", current: "S01", captain: "captain-layout", sortie: 1, attempts: 2, checkpoint: "C02",
			line: "waiting · sortie 1/3 · captain captain-layout · S01 attempt 2/3 · needs C02"},
		"naming": {status: "waiting", current: "S02", captain: "captain-naming", sortie: 1, attempts: 1, question: "Which branch?",
			line: "waiting · sortie 1/3 · captain captain-naming · S02 attempt 1/3 · needs question: Which branch?"},
		"paused": {status: "stopped", current: "S01", captain: "captain-paused", sortie: 1, attempts: 1,
			line: "stopped · sortie 1/3 · captain captain-paused · S01 attempt 1/3"},
		"rebuild": {status: "retrying", current: "S02", captain: "captain-rebuild", sortie: 2, attempts: 4,
			labels: mission.Labels{"sorties": "4", "attempts": "4"},
			line:   "retrying · sortie 2/4 · captain captain-rebuild · S02 attempt 4/4"},
		"archive": {status: "succeeded", captain: "captain-archive", sortie: 1, closedAgo: 23 * time.Hour,
			line: "succeeded · sortie 1/3 · captain captain-archive · - attempt 0/3"},
		"broken": {status: "failed", current: "S02", captain: "captain-broken", sortie: 3, attempts: 3, closedAgo: time.Hour,
			line: "failed · sortie 3/3 · captain captain-broken · S02 attempt 3/3 · needs failed"},
		"abandoned": {status: "canceled", current: "S01", captain: "captain-abandoned", sortie: 2, attempts: 1, closedAgo: 2 * time.Hour,
			line: "canceled · sortie 2/3 · captain captain-abandoned · S01 attempt 1/3"},
		"old-success": {status: "succeeded", closedAgo: 25 * time.Hour},
		"old-failure": {status: "failed", closedAgo: 25 * time.Hour},
		"old-cancel":  {status: "canceled", closedAgo: 25 * time.Hour},
	}
	now := time.Now().UTC()
	visible := map[string]example{}
	for slug, tc := range cases {
		m := mission.Mission{Repo: "dotfiles", Slug: slug, Title: slug, Goal: "list", Kind: "research", Labels: tc.labels,
			Steps: []mission.Step{{Title: "Inspect"}, {Title: "Build", Labels: tc.stepLabels}}}
		if tc.checkpoint != "" {
			m.Checkpoints = []mission.Checkpoint{{ID: tc.checkpoint, After: tc.current, Kind: "human", Question: "Approve layout?"}}
		}
		r, e := s.ledger().Create(m)
		must(t, e)
		_, e = s.ledger().Update(r.Handle, func(r *mission.Record) error {
			s := &r.State
			s.Status, s.Current, s.Sortie = tc.status, tc.current, tc.sortie
			s.Pending, s.Question = tc.checkpoint, tc.question
			if tc.closedAgo != 0 {
				s.ClosedAt = now.Add(-tc.closedAgo).Format(time.RFC3339Nano)
			}
			if tc.sortie > 1 {
				s.Sorties = append(s.Sorties, mission.Sortie{Number: 1, Captain: "captain-previous"})
			}
			if tc.sortie != 0 {
				s.Sorties = append(s.Sorties, mission.Sortie{Number: tc.sortie, Captain: tc.captain,
					Started: now.Add(-48 * time.Hour).Format(time.RFC3339Nano), Ended: s.ClosedAt})
			}
			if tc.current == "S02" || tc.status == "succeeded" {
				s.Steps["S01"] = mission.StepState{Status: "passed", Attempts: 1}
			}
			if tc.status == "succeeded" {
				s.Steps["S02"] = mission.StepState{Status: "passed", Attempts: 1}
			}
			if tc.current != "" {
				stepStatus := mission.StepPending
				switch {
				case tc.checkpoint != "":
					stepStatus = "passed"
				case tc.status == "running":
					stepStatus = "running"
				case tc.status == "retrying" || tc.status == "failed":
					stepStatus = "failed"
				}
				s.Steps[tc.current] = mission.StepState{Status: stepStatus, Attempts: tc.attempts}
			}
			if tc.checkpoint != "" {
				s.Checkpoints[tc.checkpoint] = mission.CheckState{Status: "pending", Evidence: "artifacts/001/layout.md"}
			}
			return nil
		})
		must(t, e)
		if tc.line != "" {
			visible[r.Handle] = tc
		}
	}

	checkOrder := func(t *testing.T, handles []string) {
		t.Helper()
		if len(handles) != len(visible) {
			t.Errorf("want %d missions, got %v", len(visible), handles)
		}
		seen := map[string]bool{}
		seenFinished := false
		for _, h := range handles {
			tc, ok := visible[h]
			if !ok || seen[h] {
				t.Errorf("unexpected or repeated mission %q", h)
				continue
			}
			seen[h] = true
			if tc.closedAgo != 0 {
				seenFinished = true
			} else if seenFinished {
				t.Errorf("unfinished mission %s appears after a finished mission", h)
			}
		}
	}

	vault := s.Store.VaultPath()
	t.Run("plain", func(t *testing.T) {
		text := captureStdout(t, func() {
			if code := execute([]string{"list", "--vault", vault}); code != 0 {
				t.Errorf("list exit code: %d", code)
			}
		})
		var handles []string
		for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
			h, fields, _ := strings.Cut(line, " ")
			handles = append(handles, h)
			if tc, ok := visible[h]; ok && fields != tc.line {
				t.Errorf("%s: got %q, want %q", h, fields, tc.line)
			}
		}
		checkOrder(t, handles)
	})
	t.Run("json", func(t *testing.T) {
		env := runCLI(t, "list", "--json", "--vault", vault)
		if !env.OK {
			t.Fatal(env.Error)
		}
		var records []ledger.RecordView
		must(t, json.Unmarshal(env.Data, &records))
		var handles []string
		for _, r := range records {
			handles = append(handles, r.Handle)
			tc, ok := visible[r.Handle]
			if !ok {
				continue
			}
			s := r.State
			if r.Mission.Repo+"/"+r.Mission.Slug != r.Handle || s.Status != tc.status || s.Sortie != tc.sortie || s.Current != tc.current || s.Steps[tc.current].Attempts != tc.attempts {
				t.Errorf("%s: wrong identity or state: status=%s sortie=%d current=%s steps=%v", r.Handle, s.Status, s.Sortie, s.Current, s.Steps)
			}
			if n := len(s.Sorties); tc.captain == "" && n != 0 || tc.captain != "" && (n == 0 || s.Sorties[n-1].Number != tc.sortie || s.Sorties[n-1].Captain != tc.captain) {
				t.Errorf("%s: got sorties %+v, want current captain %q", r.Handle, s.Sorties, tc.captain)
			}
			if !maps.Equal(r.Mission.Labels, tc.labels) || len(r.Mission.Steps) != 2 || r.Mission.Steps[1].ID != "S02" || !maps.Equal(r.Mission.Steps[1].Labels, tc.stepLabels) {
				t.Errorf("%s: wrong budget labels: mission=%v steps=%+v", r.Handle, r.Mission.Labels, r.Mission.Steps)
			}
			if s.Question != tc.question || s.Pending != tc.checkpoint {
				t.Errorf("%s: got checkpoint=%q question=%q, want %q and %q", r.Handle, s.Pending, s.Question, tc.checkpoint, tc.question)
			}
			if tc.checkpoint == "" {
				if r.PendingReview != nil || len(s.Checkpoints) != 0 {
					t.Errorf("%s: unexpected checkpoint: %+v", r.Handle, s.Checkpoints)
				}
			} else if r.PendingReview == nil || *r.PendingReview != (ledger.PendingReview{ID: tc.checkpoint, Question: "Approve layout?", Evidence: "artifacts/001/layout.md"}) || s.Checkpoints[tc.checkpoint].Status != "pending" {
				t.Errorf("%s: wrong pending checkpoint: %+v", r.Handle, r.PendingReview)
			}
		}
		checkOrder(t, handles)
	})
}

func TestDefineFreezesMerged(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	for _, status := range []mission.StepStatus{"passed", "pending", "failed", "running"} {
		t.Run(string(status), func(t *testing.T) {
			s, h := fixture(t)
			_, e := s.ledger().Update(h, func(r *mission.Record) error { r.State.Steps["S02"] = mission.StepState{Status: status}; return nil })
			must(t, e)
			r, e := s.ledger().Load(h)
			must(t, e)
			r.Mission.Steps[1].Title = "Edited"
			b, e := vaultfs.Markdown(r.Mission, r.Mission.Body)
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
				r, e = s.ledger().Load(h)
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
	if _, e := parseArgs([]string{"define", "--reset"}); e == nil {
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
			got, e := s.ledger().Load(h)
			must(t, e)
			if got.State.Checkpoints["C01"].Status != "accepted" || got.State.Status != "running" || len(got.State.Decisions) != 1 || got.State.Decisions[0].EvidenceHash != r.State.Checkpoints["C01"].Hash {
				t.Fatalf("accept: %+v", got.State)
			}
		})
	}
	t.Run("two pending", func(t *testing.T) {
		s, h, _, _ := pendingFixture(t)
		_, e := s.ledger().Update(h, func(r *mission.Record) error {
			r.State.Checkpoints["C02"] = mission.CheckState{Status: "pending"}
			return nil
		})
		must(t, e)
		_, e = generalCLI(t, s, "accept", h, "--note", "Approved")
		wantCode(t, e, "review_ambiguous")
		_, e = generalCLI(t, s, "accept", h, "C01", "--note", "Approved")
		must(t, e)
		r, e := s.ledger().Load(h)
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
		r, e := s.ledger().Load(h)
		must(t, e)
		if r.State.Revision != before.State.Revision || len(r.State.Attempts[0].Verifications) != len(before.State.Attempts[0].Verifications) {
			t.Fatal("accept mutated or reran checks")
		}
	})
	t.Run("changed brief", func(t *testing.T) {
		s, h, _, _ := pendingFixture(t)
		d, e := s.Store.Dir(h)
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
	before, e := s.ledger().Update(h, func(r *mission.Record) error { r.State.Status = "succeeded"; return nil })
	must(t, e)
	v, e := generalCLI(t, s, "cancel", h, "--note", "cleanup")
	must(t, e)
	r, e := s.ledger().Load(h)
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
	r, e = s.ledger().Load(h)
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
	r, e := s.ledger().Load(h)
	must(t, e)
	b, e := vaultfs.Markdown(r.Mission, r.Mission.Body)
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
	for _, cmd := range []string{"help", "list", "steps", "define", "cancel", "accept", "demo", "checks", "repo", "plan", "deploy", "launch", "claim", "complete", "fail", "reopen", "retry", "open", "run", "ask", "progress", "hook", "release", "heartbeat", "verify", "workspace", "attach", "whoami", "actors", "channels", "post", "reply", "read", "tail", "wait", "inbox", "holotable", "holo", "ui", "render", "create", "review", "bogus"} {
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
		env := runCLI(t, "--json", cmd, "--vault", s.Store.VaultPath())
		if env.OK || env.Error.Code != "usage" {
			t.Errorf("%s: %+v", cmd, env)
		}
		if cmd == "create" && !strings.Contains(env.Error.Message, "define") {
			t.Fatal(env.Error)
		}
	}
	for _, cmd := range []string{"plan", "deploy", "launch"} {
		env := runCLI(t, "--json", cmd, "--ack", "--mux", "rex", "--launch-id", "old", "--vault", s.Store.VaultPath())
		if env.OK || env.Error.Code != "usage" || !strings.Contains(env.Error.Message, "mission start") {
			t.Errorf("%s: want a migration error naming start, got %+v", cmd, env)
		}
	}
	for _, flag := range []string{"ack", "release", "launch-id", "mux"} {
		env := runCLI(t, "--json", "attach", "--as", "captain-test", "--"+flag, "old", "--vault", s.Store.VaultPath())
		if env.OK || !strings.Contains(env.Error.Message, "unknown option --"+flag) {
			t.Errorf("accepted the removed flag --%s: %+v", flag, env)
		}
	}
}

func TestDemoRecordsLoad(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	t.Setenv("REX_SESSION", "")
	t.Setenv("REX_BLOCK", "")
	t.Setenv("PATH", t.TempDir())
	vault := t.TempDir()
	seeded := runCLI(t, "demo", "--vault", vault, "--json")
	var records []mission.Record
	must(t, json.Unmarshal(seeded.Data, &records))
	states := map[string]mission.MissionStatus{}
	for _, r := range records {
		loaded := runCLI(t, "steps", r.Handle, "--record", "--vault", vault, "--json")
		var got mission.Record
		must(t, json.Unmarshal(loaded.Data, &got))
		if got.Handle != r.Handle || got.State.Status != r.State.Status {
			t.Errorf("demo record %s reloaded as %s in %s", r.Handle, got.Handle, got.State.Status)
		}
		states[r.Handle] = r.State.Status
	}
	if len(states) != 3 || states["dotfiles/lifecycle-hooks"] != "waiting" || states["dotfiles/worktree-ownership"] != "running" || states["dotfiles/mission-templates"] != "ready" {
		t.Fatalf("demo states: %v", states)
	}
	opened := runCLI(t, "open", "dotfiles/lifecycle-hooks", "S01", "--vault", vault, "--json")
	var view runs.OpenView
	must(t, json.Unmarshal(opened.Data, &view))
	if view.Action != "print" || view.Step != "S01" || !strings.Contains(view.Command, "demo-session.jsonl") {
		t.Fatalf("demo open: %+v", view)
	}
	text := captureStdout(t, func() { execute(nil) })
	if !strings.Contains(text, "Crew") || strings.Index(text, "mission list") > strings.Index(text, "Crew") || strings.Contains(text, "mission ui") {
		t.Fatal(text)
	}
}
