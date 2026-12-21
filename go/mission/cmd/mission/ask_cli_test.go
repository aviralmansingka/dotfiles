package main

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/ports/bus"
)

func askCmd(t *testing.T, s *app, argv ...string) (any, error) {
	t.Helper()
	a, err := parseArgs(append([]string{"ask"}, argv...))
	must(t, err)
	return cmdAsk(a, s)
}

func TestAskPostsBusDecision(t *testing.T) {
	s, h, claim := askFixture(t)
	first, err := askCmd(t, s, h, "S01", "--text", "Which branch?", "--option", "main; cost one day", "--recommend", "main", "--as", "trooper-test-mission-1")
	must(t, err)
	second, err := askCmd(t, s, h, "S01", "--text", "Which remote?", "--as", "captain-test-mission", "--to", "commander")
	must(t, err)
	a, b := first.(review.AskReceipt), second.(review.AskReceipt)
	if a.Message.ID == 0 || a.Message.ID == b.Message.ID || a.Message.Re == 0 || a.Message.Re != b.Message.Re || a.Message.Labels["run"] != claim.Attempt.ID {
		t.Fatalf("decisions = %+v %+v", a, b)
	}
	if a.Message.Labels["kind"] != "decision" || !strings.Contains(a.Message.Text, "Recommendation: main") || !strings.Contains(a.Next, "--label kind=answer") || !strings.Contains(a.Next, "--after "+strconv.FormatInt(a.Message.ID, 10)) {
		t.Fatalf("receipt = %+v", a)
	}
	list, err := s.asks().Asks(h)
	must(t, err)
	if len(list.Pending) != 2 || list.Pending[0].ID != a.Message.ID || list.Pending[1].ID != b.Message.ID {
		t.Fatalf("listing = %+v", list)
	}
	dir, err := s.Store.Dir(h)
	must(t, err)
	files, err := filepath.Glob(filepath.Join(dir, "asks", "*.json"))
	must(t, err)
	if len(files) != 0 {
		t.Fatalf("new asks wrote legacy files: %v", files)
	}
}

func TestAskRefusesAClosedMission(t *testing.T) {
	s, h, _ := askFixture(t)
	_, err := s.sorties().Close(h, "shipped", true)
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
	question := v.(review.AskReceipt).Message
	views, err := s.views().ListViews()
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
	r, err := s.ledger().Load(h)
	must(t, err)
	if count := s.asks().Count(r); count != 0 {
		t.Fatalf("pending_asks after answer = %d", count)
	}
	list, err := s.asks().Asks(h)
	must(t, err)
	if len(list.Pending) != 0 || len(list.Delivered) != 1 {
		t.Fatalf("listing after answer = %+v", list)
	}
}

func TestDispatchRoutesAsk(t *testing.T) {
	s, h, _ := askFixture(t)
	a, err := parseArgs([]string{"ask", h, "S01", "--text", "Which branch?", "--as", "commander", "--to", "general"})
	must(t, err)
	v, err := dispatch("ask", a, s)
	must(t, err)
	if receipt, ok := v.(review.AskReceipt); !ok || receipt.Message.ID == 0 || receipt.Message.Labels["mission.reason"] != "decision" {
		t.Fatalf("dispatch ask = %#v", v)
	}
	if !strings.Contains(help, "mission ask REPO/SLUG STEP --text") {
		t.Fatal("help does not document mission ask")
	}
}

func TestAskStoresStructuredOptions(t *testing.T) {
	s, h, _ := askFixture(t)
	v, err := askCmd(t, s, h, "S01", "--text", "Which checks gate the merge?", "--option", "go test ./...; about 90s", "--option", "holo-drive tapes", "--option", "nix flake check",
		"--multi", "--recommend", "holo-drive tapes", "--as", "trooper-test-mission-1")
	must(t, err)
	msg := v.(review.AskReceipt).Message
	want := map[string]string{bus.OptionLabel(1): "go test ./...; about 90s", bus.OptionLabel(2): "holo-drive tapes", bus.OptionLabel(3): "nix flake check", bus.LabelMulti: "true", bus.LabelRecommend: "2"}
	for k, v := range want {
		if msg.Labels[k] != v {
			t.Fatalf("label %s = %q, want %q: %+v", k, msg.Labels[k], v, msg.Labels)
		}
	}
	if !strings.Contains(msg.Text, "- holo-drive tapes\n- nix flake check\nPick one or more.\nRecommendation: holo-drive tapes") {
		t.Fatalf("text fallback = %q", msg.Text)
	}
	opts, multi := bus.DecisionOptions(msg)
	if !multi || len(opts) != 3 || opts[0].Detail != "about 90s" || !opts[1].Recommended || bus.DecisionQuestion(msg) != "Which checks gate the merge?" {
		t.Fatalf("options = %+v multi=%v question=%q", opts, multi, bus.DecisionQuestion(msg))
	}
	for _, bad := range [][]string{
		{"--option", "only one", "--multi"},
		{"--option", "main", "--option", "dev", "--recommend", "release"},
		{"--option", "; no label"},
	} {
		if _, err := askCmd(t, s, append([]string{h, "S01", "--text", "Bad?", "--as", "trooper-test-mission-1"}, bad...)...); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}
