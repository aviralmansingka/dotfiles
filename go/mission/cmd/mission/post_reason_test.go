package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPostCarriesFailureReason(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	busOK(t, "ana", "actors", "register")
	env := busOK(t, "bo", "--as", "captain-deploy", "post", "deploys", "@ana deploy failed", "--label", "mission.reason=failure")
	if env.Data.Message.Labels["mission.reason"] != "failure" {
		t.Fatalf("labels = %+v", env.Data.Message.Labels)
	}
	bad := busRun(t, "bo", "post", "deploys", "x", "--label", "mission.event=boom")
	if bad.OK || !strings.Contains(bad.Error.Code, "reserved") {
		t.Fatalf("other reserved label accepted: %+v", bad)
	}
}
