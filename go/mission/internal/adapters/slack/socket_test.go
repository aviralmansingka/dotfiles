package slack

import (
	"fmt"
	"testing"

	"github.com/slack-go/slack/slackevents"
)

func parsedMessage(t *testing.T, inner string) Message {
	t.Helper()
	ev, err := slackevents.ParseEvent([]byte(`{"type":"event_callback","event":`+inner+`}`), slackevents.OptionNoVerifyToken())
	if err != nil {
		t.Fatal(err)
	}
	m, ok := ev.InnerEvent.Data.(*slackevents.MessageEvent)
	if !ok {
		t.Fatalf("event = %T", ev.InnerEvent.Data)
	}
	return messageOf(m)
}

func TestMessageEventsMap(t *testing.T) {
	for _, c := range []struct{ json, want string }{
		{`{"type":"message","channel":"C1","user":"U1","text":"hi","ts":"1.1","thread_ts":"1.0"}`,
			"{C1 U1   hi 1.1 1.0 []}"},
		{`{"type":"message","subtype":"message_changed","channel":"C1","ts":"2.2","message":{"user":"U1","text":"new","ts":"1.1"},"previous_message":{"user":"U1","text":"old","ts":"1.1"}}`,
			"{C1 U1  message_changed new 1.1  []}"},
		{`{"type":"message","subtype":"message_deleted","channel":"C1","ts":"3.3","deleted_ts":"1.1","previous_message":{"user":"U1","text":"old","ts":"1.1"}}`,
			"{C1   message_deleted  1.1  []}"},
		{`{"type":"message","subtype":"file_share","channel":"C1","user":"U1","text":"","ts":"4.4","files":[{"id":"F1","name":"a.txt","size":5,"url_private_download":"https://files.slack.com/a"}]}`,
			"{C1 U1  file_share  4.4  [{a.txt 5 https://files.slack.com/a}]}"},
	} {
		if got := fmt.Sprint(parsedMessage(t, c.json)); got != c.want {
			t.Errorf("messageOf(%s) = %s, want %s", c.json, got, c.want)
		}
	}
}
