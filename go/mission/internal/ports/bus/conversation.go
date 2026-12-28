package bus

import "strings"

const CommanderChannel = "commander"

const CommanderProfile = "commander"

func CommanderOf(user string) string { return user + "/" + CommanderProfile }

func IsCommander(actor string) bool {
	_, profile, ok := strings.Cut(actor, "/")
	return ok && profile == CommanderProfile
}

func ConversationWith(channel string, re int64, author string) (string, bool) {
	if channel != CommanderChannel || re != 0 || IsAgent(author) {
		return "", false
	}
	return CommanderOf(author), true
}

func UnderCommander(m, root Message) bool {
	return m.Re != 0 && root.ID == m.Re && root.Re == 0 && root.DeletedAt == nil && root.Channel == m.Channel && root.Author == CommanderOf(m.Author)
}

func InConversation(actor, channel string, re int64) bool {
	return channel == CommanderChannel && re == 0 && IsCommander(actor)
}
