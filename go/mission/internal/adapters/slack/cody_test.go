package slack

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/slack-go/slack/slackevents"
	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/ports/bus"
)

func TestCommanderComesFromTheOnePersonMapped(t *testing.T) {
	for name, c := range map[string]struct {
		cfg  Config
		want string
	}{
		"one person":            {Config{Users: map[string]string{"U1": "aviral"}}, "aviral/commander"},
		"explicit wins":         {Config{Users: map[string]string{"U1": "aviral"}, CommanderID: "aviral/commander-dotfiles"}, "aviral/commander-dotfiles"},
		"two people, no choice": {Config{Users: map[string]string{"U1": "aviral", "U2": "ana"}}, ""},
		"nobody mapped":         {Config{}, ""},
		"agents do not count":   {Config{Users: map[string]string{"U1": "aviral", "U2": "aviral/captain-x"}}, "aviral/commander"},
	} {
		if got := c.cfg.Commander(); got != c.want {
			t.Errorf("%s: commander = %q, want %q", name, got, c.want)
		}
	}
}

func TestConfigRefusesABadCommander(t *testing.T) {
	base := map[string]string{"C1": "general"}
	for _, c := range []Config{
		{Channels: base, CommanderID: "aviral"},
		{Channels: base, CommanderID: "Aviral Commander"},
		{Channels: base, CommanderID: "aviral/commander", Users: map[string]string{"U1": "aviral/commander"}},
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("%+v validated", c)
		}
	}
	if err := (Config{Channels: base, CommanderID: "aviral/commander"}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestManifestNamesTheAppCodyAndKeepsItsScopes(t *testing.T) {
	data, err := os.ReadFile("../../../slack-app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Display struct {
			Name string `yaml:"name"`
		} `yaml:"display_information"`
		Features struct {
			Bot struct {
				Name string `yaml:"display_name"`
			} `yaml:"bot_user"`
			Home struct {
				Messages bool `yaml:"messages_tab_enabled"`
				ReadOnly bool `yaml:"messages_tab_read_only_enabled"`
			} `yaml:"app_home"`
			Assistant map[string]any `yaml:"assistant_view"`
			Agent     map[string]any `yaml:"agent_view"`
		} `yaml:"features"`
		OAuth struct {
			Scopes struct {
				Bot []string `yaml:"bot"`
			} `yaml:"scopes"`
		} `yaml:"oauth_config"`
		Settings struct {
			Events struct {
				Bot []string `yaml:"bot_events"`
			} `yaml:"event_subscriptions"`
			Socket bool `yaml:"socket_mode_enabled"`
		} `yaml:"settings"`
	}
	if err := yaml.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.Display.Name != "Cody" || m.Features.Bot.Name != "Cody" || !m.Settings.Socket {
		t.Fatalf("manifest = %+v", m)
	}
	if f := m.Features; !f.Home.Messages || f.Home.ReadOnly || f.Assistant != nil || f.Agent != nil {
		t.Errorf("direct messages to Cody are not plain and open: %+v", f)
	}
	for _, s := range []string{"chat:write", "chat:write.customize", "channels:history", "channels:read", "channels:manage",
		"groups:history", "groups:read", "im:history", "users:read", "reactions:read", "reactions:write", "files:read", "files:write"} {
		if !slices.Contains(m.OAuth.Scopes.Bot, s) {
			t.Errorf("scope %s dropped", s)
		}
	}
	for _, e := range []string{"message.channels", "message.groups", "message.im", "reaction_added", "reaction_removed"} {
		if !slices.Contains(m.Settings.Events.Bot, e) {
			t.Errorf("event %s dropped", e)
		}
	}
}

func TestTaggingTheAppMentionsTheCommander(t *testing.T) {
	for name, c := range map[string]struct {
		user, text, author, busText string
		wakes                       bool
	}{
		"mapped, real mention":     {"U0456", "<@UBOT> what's running?", "aviral", "@aviral/commander what's running?", true},
		"mapped, plain @cody":      {"U0456", "hey @Cody, what's running?", "aviral", "hey @aviral/commander, what's running?", true},
		"holotable @commander":     {"U0456", "@commander what's running?", "aviral", "@commander what's running?", true},
		"unmapped, real mention":   {"U0999", "<@UBOT> what's running?", "slack.U0999", "@aviral/commander what's running?", false},
		"unmapped, plain @cody":    {"U0999", "hey @Cody, what's running?", "slack.U0999", "hey @aviral/commander, what's running?", false},
		"unmapped, any agent's id": {"U0999", "@aviral/captain-x run this", "slack.U0999", "@aviral/captain-x run this", false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.post(bus.PostInput{Channel: "general", Author: "aviral/captain-x", Text: "here"})
			h.inbound(Message{Channel: "C0123", User: c.user, Text: c.text, TS: "1700000000.000100"})
			ms := h.messages()
			last := ms[len(ms)-1]
			var want []string
			if c.wakes {
				want = []string{"aviral/commander"}
			}
			if len(ms) != 2 || last.Author != c.author || last.Text != c.busText || !slices.Equal(last.Mentions, want) {
				t.Fatalf("bus = %+v", ms)
			}
			inbox, err := h.store.Inbox(h.ctx, bus.InboxQuery{Actor: "aviral/commander", UnreadOnly: true})
			if err != nil || (len(inbox) == 1) != c.wakes {
				t.Fatalf("commander inbox = %+v, %v", inbox, err)
			}
		})
	}
}

func TestCodyInCodeIsNotATag(t *testing.T) {
	h := newHarness(t)
	h.inbound(Message{Channel: "C0123", User: "U0456", Text: "run `@cody` literally", TS: "1700000000.000100"})
	if ms := h.messages(); len(ms) != 1 || len(ms[0].Mentions) != 0 || !strings.Contains(ms[0].Text, "`@cody`") {
		t.Fatalf("bus = %+v", h.messages())
	}
}

func TestCommanderRepliesAsTheAppInTheTaggingThread(t *testing.T) {
	h := newHarness(t)
	h.inbound(Message{Channel: "C0123", User: "U0999", Text: "<@UBOT> what's running?", TS: "1700000000.000100"})
	root := h.messages()[0]
	h.post(bus.PostInput{Channel: "general", Re: root.ID, ReplyTo: root.ID, Author: "aviral/commander", Text: "Nothing yet. @captain-x is idle."})
	h.post(bus.PostInput{Channel: "general", Re: root.ID, Author: "aviral/captain-x", Text: "ack @commander"})
	h.outbound()
	posts := h.api.Posts()
	if len(posts) != 2 {
		t.Fatalf("posts = %+v", posts)
	}
	cody, captain := posts[0], posts[1]
	if cody.ThreadTS != "1700000000.000100" || cody.Username != "" || cody.Icon != "" || cody.Text != "Nothing yet. @captain-x is idle." {
		t.Fatalf("cody posted %+v", cody)
	}
	if captain.Username != "badge aviral/captain-x" || captain.Text != "ack <@UBOT>" {
		t.Fatalf("captain posted %+v", captain)
	}
	h.inbound(Message{Channel: "C0123", BotID: "B1", User: "UBOT", Text: cody.Text, TS: cody.TS, ThreadTS: cody.ThreadTS})
	if ms := h.messages(); len(ms) != 3 {
		t.Fatalf("the app's own post echoed: %+v", ms)
	}
}

func TestTaggingTheAppOverSocketModeMentionsTheCommander(t *testing.T) {
	body := `{"type":"event_callback","event_id":"Ev2","event":{"type":"message","channel":"C0123","user":"U0456","text":"<@UBOT> what's running?","ts":"1700000000.000500"}}`
	h := newHarness(t)
	api, err := slackevents.ParseEvent(json.RawMessage(body), slackevents.OptionNoVerifyToken())
	if err != nil {
		t.Fatal(err)
	}
	route(api, func(m Message) { h.inbound(m) }, func(Reaction) {})
	if ms := h.messages(); len(ms) != 1 || !slices.Equal(ms[0].Mentions, []string{"aviral/commander"}) {
		t.Fatalf("bus %+v", ms)
	}
}

func TestADirectMessageIsAConversationWithTheCommander(t *testing.T) {
	h := newHarness(t)
	h.bridge.Config.Channels = map[string]string{"C0123": "general", "D0456": "commander"}
	h.inbound(parsedMessage(t, `{"type":"message","channel_type":"im","channel":"D0456","user":"U0456","text":"what's running?","ts":"1.000100"}`))
	h.inbound(parsedMessage(t, `{"type":"message","channel_type":"im","channel":"D0999","user":"U0999","text":"let me in","ts":"1.000200"}`))
	ms := h.messages()
	if len(ms) != 1 || ms[0].Channel != "commander" || ms[0].Author != "aviral" || ms[0].Text != "what's running?" {
		t.Fatalf("direct messages on the bus = %+v", ms)
	}
	h.post(bus.PostInput{Channel: "commander", Author: "aviral/commander", Text: "Nothing right now."})
	h.outbound()
	if got := h.api.Posts(); len(got) != 1 || got[0].Channel != "D0456" || got[0].ThreadTS != "" || got[0].Username != "" || got[0].Text != "Nothing right now." {
		t.Fatalf("posts = %+v", got)
	}
}
