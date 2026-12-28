package bus

import "strings"

type Audience struct {
	Tagged    string
	Holder    string
	Captain   string
	Commanded bool
}

func Addressed(channel string, in PostInput) bool {
	_, mission := MissionSlug(channel)
	return mission && !IsAgent(in.Author) && len(in.Mentions) == 0 && !(in.Reserved && in.Labels["kind"] != "")
}

func CaptainsOf(channel string) string {
	slug, _ := MissionSlug(channel)
	return "%/captain-" + slug
}

func (a Audience) Addressee(channel, author string) string {
	slug, mission := MissionSlug(channel)
	captain := author + "/captain-" + slug
	switch {
	case !mission || IsAgent(author) || a.Captain != "" && a.Captain != captain:
		return ""
	case a.Tagged != "":
		return a.Tagged
	case a.Captain != "" && strings.HasPrefix(a.Holder, author+"/"):
		return a.Holder
	case a.Captain != "":
		return a.Captain
	case a.Commanded:
		return CommanderOf(author)
	}
	return ""
}

func UntaggedReason(root int64) string {
	if root == 0 {
		return ReasonChannel
	}
	return ReasonThread
}
