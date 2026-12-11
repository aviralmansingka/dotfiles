package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/bus"
)

func askCmd(t *testing.T, s *App, argv ...string) (any, error) {
	t.Helper()
	a, err := platform.ParseArgs(append([]string{"ask"}, argv...))
	must(t, err)
	return cmdAsk(a, s)
}

func askFixture(t *testing.T) (*App, string, mission.Claim) {
	t.Helper()
	t.Setenv("USER", "ask-test")
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	for _, key := range []string{"MISSION_HANDLE", "MISSION_RUN", "MISSION_ATTEMPT", "MISSION_STEP", "MISSION_ACTOR"} {
		t.Setenv(key, "")
	}
	s, h := fixture(t)
	return s, h, claimTest(t, s, h)
}

func TestAskPostsBusDecision(t *testing.T) {
	s, h, claim := askFixture(t)
	first, err := askCmd(t, s, h, "S01", "--text", "Which branch?", "--option", "main; cost one day", "--recommend", "main", "--as", "trooper-test-mission-1")
	must(t, err)
	second, err := askCmd(t, s, h, "S01", "--text", "Which remote?", "--as", "captain-test-mission", "--to", "commander")
	must(t, err)
	a, b := first.(askReceipt), second.(askReceipt)
	if a.Message.ID == 0 || a.Message.ID == b.Message.ID || a.Message.Re == 0 || a.Message.Re != b.Message.Re || a.Message.Labels["run"] != claim.Attempt.ID {
		t.Fatalf("decisions = %+v %+v", a, b)
	}
	if a.Message.Labels["kind"] != "decision" || !strings.Contains(a.Message.Text, "Recommendation: main") || !strings.Contains(a.Next, "--label kind=answer") || !strings.Contains(a.Next, "--after "+strconv.FormatInt(a.Message.ID, 10)) {
		t.Fatalf("receipt = %+v", a)
	}
	list, err := s.asks(h)
	must(t, err)
	if len(list.Pending) != 2 || list.Pending[0].ID != a.Message.ID || list.Pending[1].ID != b.Message.ID {
		t.Fatalf("listing = %+v", list)
	}
	dir, err := s.dir(h)
	must(t, err)
	files, err := filepath.Glob(filepath.Join(dir, "asks", "*.json"))
	must(t, err)
	if len(files) != 0 {
		t.Fatalf("new asks wrote legacy files: %v", files)
	}
}

func TestAskRefusesAClosedMission(t *testing.T) {
	s, h, _ := askFixture(t)
	_, err := s.close(h, "shipped", true)
	must(t, err)
	_, err = askCmd(t, s, h, "S01", "--text", "Can I reopen this?")
	wantCode(t, err, "closed_mission")
	if !strings.Contains(err.Error(), "mission define dotfiles/NAME") {
		t.Fatalf("refusal omits new-mission hint: %v", err)
	}
}

func TestAskRefusesInvalidInput(t *testing.T) {
	s, h, _ := askFixture(t)
	for _, argv := range [][]string{{h}, {h, "--text", "   "}, {h, "--text", "Question?", "--kind", "urgent"}, {h, "--text", "Question?", "--to", "stranger"}, {h, "S01", "--step", "S02", "--text", "Question?"}} {
		_, err := askCmd(t, s, argv...)
		wantCode(t, err, "usage")
	}
	_, err := askCmd(t, s, "dotfiles/missing", "S01", "--text", "Question?")
	wantCode(t, err, "not_found")
	_, err = askCmd(t, s, h, "S02", "--text", "Wrong step?")
	wantCode(t, err, "run_mismatch")
	_, err = askCmd(t, s, h, "S01", "--text", "Wrong run?", "--attempt", "missing")
	if err == nil {
		t.Fatal("unknown run accepted")
	}
}

func TestPendingAskCountUsesBusAnswers(t *testing.T) {
	s, h, claim := askFixture(t)
	v, err := askCmd(t, s, h, "S01", "--text", "Which branch?")
	must(t, err)
	question := v.(askReceipt).Message
	views, err := s.listViews()
	must(t, err)
	for _, view := range views {
		if view.Handle == h && view.PendingAsks != 1 {
			t.Fatalf("pending_asks = %d", view.PendingAsks)
		}
	}
	b, err := s.Bus()
	must(t, err)
	_, err = b.Post(context.Background(), bus.PostInput{Author: "ask-test", Channel: question.Channel, Re: question.Re, Text: "Use main", Reserved: true, Labels: map[string]string{"kind": "answer", "step": "S01", "run": claim.Attempt.ID, "mission.handle": h, "mission.decision": question.Labels["mission.decision"]}})
	must(t, err)
	r, err := s.load(h)
	must(t, err)
	if count := s.askCount(r); count != 0 {
		t.Fatalf("pending_asks after answer = %d", count)
	}
	list, err := s.asks(h)
	must(t, err)
	if len(list.Pending) != 0 || len(list.Delivered) != 1 {
		t.Fatalf("listing after answer = %+v", list)
	}
}

func TestAskImportRetriesWithoutDuplicates(t *testing.T) {
	s, h, claim := askFixture(t)
	dir, err := s.dir(h)
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(dir, "asks"), 0700))
	old := Ask{ID: "old", Handle: h, Step: "S01", Attempt: claim.Attempt.ID, Text: "Which legacy branch?", Kind: "question"}
	data, err := json.Marshal(old)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "asks", "a.json"), data, 0600))
	bad := filepath.Join(dir, "asks", "b.json")
	must(t, os.WriteFile(bad, []byte("{"), 0600))
	_, err = s.asks(h)
	wantCode(t, err, "invalid_ask")
	if _, err := os.Stat(filepath.Join(dir, ".asks-imported")); !os.IsNotExist(err) {
		t.Fatalf("failed import left marker: %v", err)
	}
	must(t, os.Remove(bad))
	list, err := s.asks(h)
	must(t, err)
	if len(list.Pending) != 1 {
		t.Fatalf("retry duplicated legacy ask: %+v", list)
	}
	list, err = s.asks(h)
	must(t, err)
	if len(list.Pending) != 1 {
		t.Fatalf("marker did not prevent import: %+v", list)
	}
	got, err := platform.BoundedFile(filepath.Join(dir, "asks", "a.json"), 1<<20)
	must(t, err)
	if string(got) != string(data) {
		t.Fatal("import rewrote legacy file")
	}
}

func TestAskImportRefusesUnsafeFiles(t *testing.T) {
	for _, unsafe := range []string{"symlink", "oversize"} {
		t.Run(unsafe, func(t *testing.T) {
			s, h, _ := askFixture(t)
			dir, err := s.dir(h)
			must(t, err)
			must(t, os.MkdirAll(filepath.Join(dir, "asks"), 0700))
			path := filepath.Join(dir, "asks", "unsafe.json")
			if unsafe == "symlink" {
				outside := filepath.Join(t.TempDir(), "outside.json")
				must(t, os.WriteFile(outside, []byte(`{"text":"outside"}`), 0600))
				must(t, os.Symlink(outside, path))
			} else {
				must(t, os.WriteFile(path, []byte(strings.Repeat("x", (1<<20)+1)), 0600))
			}
			if _, err := s.asks(h); err == nil {
				t.Fatal("unsafe ask imported")
			}
		})
	}
}

func TestCaptainBriefNamesTheAskChannel(t *testing.T) {
	s, h, _ := askFixture(t)
	r, err := s.load(h)
	must(t, err)
	brief := captainOrders(r)
	for _, want := range []string{"mission ask " + h, "<full briefing>", "what you tried, and the decision you need", "it is the record", "ask_user_question", "never treat an unanswered menu as sent", "Then stop"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("captain brief does not say %q:\n%s", want, brief)
		}
	}
}

func TestDispatchRoutesAsk(t *testing.T) {
	s, h, _ := askFixture(t)
	a, err := platform.ParseArgs([]string{"ask", h, "S01", "--text", "Which branch?", "--as", "commander", "--to", "general"})
	must(t, err)
	v, err := dispatch("ask", a, s)
	must(t, err)
	if receipt, ok := v.(askReceipt); !ok || receipt.Message.ID == 0 || receipt.Message.Labels["mission.reason"] != "decision" {
		t.Fatalf("dispatch ask = %#v", v)
	}
	if !strings.Contains(help, "mission ask REPO/SLUG STEP --text") {
		t.Fatal("help does not document mission ask")
	}
}
