package main

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/slack"
	"mission.local/prototype/internal/adapters/slack/slacktest"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

func TestSlackReplyAnswersDecision(t *testing.T) {
	s, h, claim := askFixture(t)
	dir, err := s.Store.Dir(h)
	must(t, err)
	t.Setenv("MISSION_STATE", t.TempDir())
	args, err := parseArgs([]string{"slack", "run", "--state-dir", filepath.Dir(filepath.Dir(filepath.Dir(dir)))})
	must(t, err)
	s.Projects = s.Store.Registry.(missions.Projects)
	must(t, s.Projects.PutMissionProject(t.Context(), mission.Project{Name: "Mission Control", Repo: "dotfiles"}))
	v, err := askCmd(t, s, h, "S01", "--text", "Which branch?", "--to", "general", "--as", "commander")
	must(t, err)
	question := v.(review.AskReceipt).Message
	store, err := s.Bus()
	must(t, err)
	ctx := context.Background()
	api := &slacktest.API{}
	bridge := &slack.Bridge{Store: decisionBus{Store: store, Args: args}, API: api, BotUser: "UBOT", Username: slackUsername,
		Config: slack.Config{Channels: map[string]string{"C0456": "commander"}, Users: map[string]string{"U0456": "ask-test"}}}
	head, err := store.Head(ctx)
	must(t, err)
	must(t, bridge.Outbound(ctx, 0, head))
	posts := api.Posts()
	if len(posts) != 1 || posts[0].Channel != "C0456" || posts[0].Username != "" || posts[0].Icon != "" {
		t.Fatalf("decision not sent to Slack: %+v", posts)
	}
	reply := slack.Message{Channel: "C0456", User: "U0456", Text: "Use main", TS: "1800000001.000001", ThreadTS: posts[0].TS}
	must(t, bridge.Inbound(ctx, reply))
	must(t, bridge.Inbound(ctx, reply))
	answers, err := store.Read(ctx, bus.ReadFilter{Channel: bus.CommanderChat("Mission Control"), Labels: map[string]string{"kind": "answer"}})
	must(t, err)
	if len(answers) != 1 {
		t.Fatalf("answers = %+v", answers)
	}
	answer := answers[0]
	want := map[string]string{"kind": "answer", "step": "S01", "run": claim.Attempt.ID, "mission.handle": h, "mission.question": strconv.FormatInt(question.ID, 10)}
	for k, value := range want {
		if answer.Labels[k] != value {
			t.Fatalf("answer label %s = %q, want %q: %+v", k, answer.Labels[k], value, answer)
		}
	}
	if answer.Re != question.ID || answer.Author != "ask-test" || answer.Text != "Use main" {
		t.Fatalf("answer = %+v", answer)
	}
	r, err := s.ledger().Load(h)
	must(t, err)
	decisions := 0
	for _, event := range r.State.Attempts[0].Events {
		if event.Type == "decision" && event.Actor == "ask-test" && event.Summary == "Use main" {
			decisions++
		}
	}
	relayed, err := store.Read(ctx, bus.ReadFilter{Thread: r.State.Steps["S01"].ThreadID, Labels: map[string]string{"kind": "answer"}})
	must(t, err)
	if decisions != 1 || len(relayed) != 1 {
		t.Fatalf("decision recorded %d times, relayed %+v", decisions, relayed)
	}
	head, err = store.Head(ctx)
	must(t, err)
	must(t, bridge.Outbound(ctx, 0, head))
	if posts := api.Posts(); len(posts) != 1 {
		t.Fatalf("the Slack answer echoed back: %+v", posts)
	}
}

func TestSlackRunNeedsTokensFromEnv(t *testing.T) {
	t.Setenv("MISSION_SLACK_APP_TOKEN", "")
	t.Setenv("MISSION_SLACK_BOT_TOKEN", "xoxb-1")
	a, err := parseArgs([]string{"slack", "run"})
	must(t, err)
	if err := runSlack(context.Background(), a); err == nil || !strings.Contains(err.Error(), "MISSION_SLACK_APP_TOKEN") {
		t.Fatalf("missing token error = %v", err)
	}
}
