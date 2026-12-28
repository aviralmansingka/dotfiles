package linear

import (
	"crypto/sha256"
	"fmt"
	"regexp"

	"mission.local/prototype/internal/domain/mission"
)

const endpoint = "https://api.linear.app/graphql"

var defaults = map[mission.MissionStatus]string{
	mission.StatusReady: "Todo", mission.StatusStopped: "Todo",
	mission.StatusRunning: "In Progress", mission.StatusParked: "In Progress", mission.StatusRetrying: "In Progress",
	mission.StatusWaiting: "In Review", mission.StatusMerging: "In Review", mission.StatusSucceeded: "Done",
	mission.StatusFailed: "Canceled", mission.StatusCanceled: "Canceled",
}

var teamUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`)

type issue struct{ ID, URL string }

type label struct {
	ID, Name string
	IsGroup  bool
	Parent   node
}

const createLabel = `mutation Label($input: IssueLabelCreateInput!) {
  issueLabelCreate(input: $input) { success issueLabel { id } }
}`

func stableID(key string) string {
	sum := sha256.Sum256([]byte(key))
	sum[6] = sum[6]&0x0f | 0x40
	sum[8] = sum[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}
