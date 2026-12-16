package slack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"mission.local/prototype/internal/ports/bus"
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

func (c *Client) UpdateMessage(ctx context.Context, channel, ts, text string) error {
	_, _, _, err := c.api.UpdateMessageContext(ctx, channel, ts, slack.MsgOptionText(text, false))
	return err
}

func (c *Client) DeleteMessage(ctx context.Context, channel, ts string) error {
	_, _, err := c.api.DeleteMessageContext(ctx, channel, ts)
	return ignore(err, "message_not_found")
}

func (c *Client) AddReaction(ctx context.Context, channel, ts, name string) error {
	return ignore(c.api.AddReactionContext(ctx, name, slack.NewRefToMessage(channel, ts)), "already_reacted")
}

func (c *Client) RemoveReaction(ctx context.Context, channel, ts, name string) error {
	return ignore(c.api.RemoveReactionContext(ctx, name, slack.NewRefToMessage(channel, ts)), "no_reaction")
}

func ignore(err error, code string) error {
	var slackErr slack.SlackErrorResponse
	if (errors.As(err, &slackErr) && slackErr.Err == code) || (err != nil && err.Error() == code) {
		return nil
	}
	return err
}

func (c *Client) UploadFile(ctx context.Context, channel, threadTS, name string, data []byte) error {
	up, err := c.api.GetUploadURLExternalContext(ctx, slack.GetUploadURLExternalParameters{FileName: name, FileSize: len(data)})
	if err != nil {
		return fmt.Errorf("files.getUploadURLExternal: %w", err)
	}
	if err := c.api.UploadToURL(ctx, slack.UploadToURLParameters{UploadURL: up.UploadURL, Filename: name, Reader: bytes.NewReader(data)}); err != nil {
		return fmt.Errorf("file upload: %w", err)
	}
	_, err = c.api.CompleteUploadExternalContext(ctx, slack.CompleteUploadExternalParameters{
		Files: []slack.FileSummary{{ID: up.FileID, Title: name}}, Channel: channel, ThreadTimestamp: threadTS})
	if err != nil {
		return fmt.Errorf("files.completeUploadExternal: %w", err)
	}
	return nil
}

func (c *Client) DownloadFile(ctx context.Context, url string, limit int64) ([]byte, error) {
	w := &capped{limit: limit}
	if err := c.api.GetFileContext(ctx, url, w); err != nil {
		return nil, err
	}
	return w.buf.Bytes(), nil
}

type capped struct {
	buf   bytes.Buffer
	limit int64
}

func (w *capped) Write(p []byte) (int, error) {
	if int64(w.buf.Len()+len(p)) > w.limit {
		return 0, fmt.Errorf("%w: the limit is %d bytes", bus.ErrTooLarge, w.limit)
	}
	return w.buf.Write(p)
}

var _ io.Writer = (*capped)(nil)

func (c *Client) Listen(ctx context.Context, onMessage func(Message), onReaction func(Reaction)) error {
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
			switch e := api.InnerEvent.Data.(type) {
			case *slackevents.MessageEvent:
				onMessage(messageOf(e))
			case *slackevents.ReactionAddedEvent:
				onReaction(Reaction{Channel: e.Item.Channel, TS: e.Item.Timestamp, User: e.User, Name: e.Reaction})
			case *slackevents.ReactionRemovedEvent:
				onReaction(Reaction{Channel: e.Item.Channel, TS: e.Item.Timestamp, User: e.User, Name: e.Reaction, Removed: true})
			}
		}
	}
}

func messageOf(e *slackevents.MessageEvent) Message {
	m := Message{Channel: e.Channel, User: e.User, BotID: e.BotID, SubType: e.SubType, Text: e.Text, TS: e.TimeStamp, ThreadTS: e.ThreadTimeStamp}
	switch e.SubType {
	case "message_changed":
		if e.Message != nil {
			m.User, m.BotID, m.Text, m.TS, m.ThreadTS = e.Message.User, e.Message.BotID, e.Message.Text, e.Message.Timestamp, e.Message.ThreadTimestamp
		}
	case "message_deleted":
		m.TS = e.DeletedTimeStamp
	}
	if e.Message != nil {
		for _, f := range e.Message.Files {
			m.Files = append(m.Files, File{Name: f.Name, Size: int64(f.Size), URL: f.URLPrivateDownload})
		}
	}
	return m
}
