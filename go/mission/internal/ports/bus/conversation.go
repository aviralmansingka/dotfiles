package bus

import (
	"hash/crc32"
	"slices"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

const CommanderChannel = "commander"

const CommanderProfile = "commander"

const commsPrefix = "comms/"

func CommanderChat(project string) string {
	if project == "" {
		return CommanderChannel
	}
	return commsPrefix + strings.ReplaceAll(strings.ToLower(project), " ", "-")
}

func IsCommanderChat(channel string) bool {
	name, comms := strings.CutPrefix(channel, commsPrefix)
	return channel == CommanderChannel || comms && !strings.Contains(name, "/")
}

func ChatProject(projects []mission.Project, channel string) (mission.Project, bool) {
	name, comms := strings.CutPrefix(channel, commsPrefix)
	if !comms || !IsCommanderChat(channel) {
		return mission.Project{}, false
	}
	for _, p := range projects {
		if CommanderChat(p.Name) == channel {
			return p, true
		}
	}
	return mission.Project{Name: name, Repo: name}, true
}

func ConversationID(channel string) int64 {
	if channel == CommanderChannel {
		return 0
	}
	return -int64(crc32.ChecksumIEEE([]byte(channel)))
}

func CommanderOf(user string) string { return user + "/" + CommanderProfile }

func IsCommander(actor string) bool {
	_, profile, ok := strings.Cut(actor, "/")
	return ok && profile == CommanderProfile
}

func ConversationWith(channel string, re int64, author string) (string, bool) {
	if !IsCommanderChat(channel) || re != 0 || IsAgent(author) {
		return "", false
	}
	return CommanderOf(author), true
}

func UnderCommander(m, root Message) bool {
	return m.Re != 0 && root.ID == m.Re && root.Re == 0 && root.DeletedAt == nil && root.Channel == m.Channel && root.Author == CommanderOf(m.Author)
}

func AnswersInChat(actor, channel string, thread []Message) bool {
	return IsCommanderChat(channel) && IsCommander(actor) && !slices.ContainsFunc(thread, func(m Message) bool {
		return m.Re != 0 && m.DeletedAt == nil && slices.Contains(m.Mentions, actor)
	})
}

func InConversation(actor, channel string, re int64) bool {
	return IsCommanderChat(channel) && re == 0 && IsCommander(actor)
}
