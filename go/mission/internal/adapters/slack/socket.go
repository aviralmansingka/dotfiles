package slack

import (
	"context"
	"fmt"
	"strings"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"
)

type Client struct {
	api    *slack.Client
	socket *socketmode.Client
}

func Dial(appToken, botToken string) (*Client, error) {
	if !strings.HasPrefix(appToken, "xapp-") {
		return nil, fmt.Errorf("MISSION_SLACK_APP_TOKEN must be an app-level token (xapp-...) with connections:write")
	}
	if !strings.HasPrefix(botToken, "xoxb-") {
		return nil, fmt.Errorf("MISSION_SLACK_BOT_TOKEN must be a bot token (xoxb-...)")
	}
	api := slack.New(botToken, slack.OptionAppLevelToken(appToken))
	return &Client{api: api, socket: socketmode.New(api)}, nil
}

func (c *Client) BotUser(ctx context.Context) (string, error) {
	auth, err := c.api.AuthTestContext(ctx)
	if err != nil {
		return "", fmt.Errorf("slack auth.test: %w", err)
	}
	return auth.UserID, nil
}

func (c *Client) PostMessage(ctx context.Context, channel, threadTS, username, text string) (string, error) {
	options := []slack.MsgOption{slack.MsgOptionText(text, false), slack.MsgOptionUsername(username)}
	if threadTS != "" {
		options = append(options, slack.MsgOptionTS(threadTS))
	}
	_, ts, err := c.api.PostMessageContext(ctx, channel, options...)
	return ts, err
}

func (c *Client) UserName(ctx context.Context, user string) (string, error) {
	u, err := c.api.GetUserInfoContext(ctx, user)
	if err != nil {
		return "", err
	}
	if u.Profile.DisplayName != "" {
		return u.Profile.DisplayName, nil
	}
	return u.RealName, nil
}

func (c *Client) Listen(ctx context.Context, handle func(Message)) error {
	done := make(chan error, 1)
	go func() { done <- c.socket.RunContext(ctx) }()
	for {
		select {
		case err := <-done:
			return err
		case evt, open := <-c.socket.Events:
			if !open {
				return <-done
			}
			if evt.Type != socketmode.EventTypeEventsAPI || evt.Request == nil {
				continue
			}
			c.socket.Ack(*evt.Request)
			api, ok := evt.Data.(slackevents.EventsAPIEvent)
			if !ok || api.Type != slackevents.CallbackEvent {
				continue
			}
			if m, ok := api.InnerEvent.Data.(*slackevents.MessageEvent); ok {
				handle(Message{Channel: m.Channel, User: m.User, BotID: m.BotID, SubType: m.SubType, Text: m.Text, TS: m.TimeStamp, ThreadTS: m.ThreadTimeStamp})
			}
		}
	}
}
