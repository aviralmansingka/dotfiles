package bus

import (
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestAProjectsChatFindsItsProject(t *testing.T) {
	projects := []mission.Project{{Name: "Mission Control", Repo: "dotfiles", Label: "area:missions"}}
	for channel, want := range map[string]string{"comms/mission-control": "Mission Control", "comms/vault": "vault", "commander": "", "m/dotfiles/x": "", "comms/a/b": ""} {
		if p, ok := ChatProject(projects, channel); p.Name != want || ok != (want != "") {
			t.Errorf("%s = %+v, %v", channel, p, ok)
		}
	}
	if CommanderChat("") != CommanderChannel || CommanderChat("Mission Control") != "comms/mission-control" || ValidChannel(CommanderChat("Mission Control")) != nil {
		t.Errorf("chats = %s, %s", CommanderChat(""), CommanderChat("Mission Control"))
	}
	if ConversationID(CommanderChannel) != 0 || ConversationID("comms/a") >= 0 || ConversationID("comms/a") == ConversationID("comms/b") {
		t.Error("two chats share one conversation")
	}
}
