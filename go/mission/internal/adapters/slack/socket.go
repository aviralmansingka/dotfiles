package slack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"mission.local/prototype/internal/ports/bus"
)

type Client struct {
	api    *slack.Client
	socket *socketmode.Client
	user   string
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

// NewClient is a Web API client without Socket Mode, for the Events API.
func NewClient(botToken string) (*Client, error) {
	if !strings.HasPrefix(botToken, "xoxb-") {
		return nil, fmt.Errorf("MISSION_SLACK_BOT_TOKEN must be a bot token (xoxb-...)")
	}
	return &Client{api: slack.New(botToken)}, nil
}

func (c *Client) BotUser(ctx context.Context) (user string, scopes []string, err error) {
	auth, err := c.api.AuthTestContext(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("slack auth.test: %w", err)
	}
	c.user = auth.UserID
	for _, s := range strings.Split(auth.Header.Get("X-OAuth-Scopes"), ",") {
		scopes = append(scopes, strings.TrimSpace(s))
	}
	return auth.UserID, scopes, nil
}

func (c *Client) PostMessage(ctx context.Context, channel, threadTS, username, icon, text string) (string, error) {
	options := []slack.MsgOption{slack.MsgOptionText(text, false)}
	if username != "" {
		options = append(options, slack.MsgOptionUsername(username))
	}
	if icon != "" {
		options = append(options, slack.MsgOptionIconEmoji(icon))
	}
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

func (c *Client) ChannelName(ctx context.Context, channel string) (string, error) {
	ch, err := c.api.GetConversationInfoContext(ctx, &slack.GetConversationInfoInput{ChannelID: channel})
	if err != nil {
		return "", err
	}
	return ch.Name, nil
}

func (c *Client) BotReactions(ctx context.Context, channel, ts string) ([]string, error) {
	item, err := c.api.GetReactionsContext(ctx, slack.NewRefToMessage(channel, ts), slack.GetReactionsParameters{Full: true})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range item.Reactions {
		if slices.Contains(r.Users, c.user) {
			out = append(out, r.Name)
		}
	}
	return out, nil
}

func (c *Client) SetStatus(ctx context.Context, channel, threadTS, status string) error {
	return c.api.SetAssistantThreadsStatusContext(ctx, slack.AssistantThreadsSetStatusParameters{ChannelID: channel, ThreadTS: threadTS, Status: status})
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
			if api, ok := evt.Data.(slackevents.EventsAPIEvent); ok {
				route(api, onMessage, onReaction)
			}
		}
	}
}

// route hands a callback event to its handler; Socket Mode and the Events
// API share it.
func route(api slackevents.EventsAPIEvent, onMessage func(Message), onReaction func(Reaction)) {
	if api.Type != slackevents.CallbackEvent {
		return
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
