package slack

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

type API interface {
	PostMessage(ctx context.Context, channel, threadTS, username, text string) (ts string, err error)
	UserName(ctx context.Context, user string) (string, error)
}

type Message struct {
	Channel  string
	User     string
	BotID    string
	SubType  string
	Text     string
	TS       string
	ThreadTS string
}

type Bridge struct {
	Store    bus.Store
	API      API
	Config   Config
	BotUser  string
	Username func(actor string) string
	Report   func(error)

	mu sync.Mutex
}

const catchUpWindow = 100

const retryDelay = 5 * time.Second

func (b *Bridge) Inbound(ctx context.Context, m Message) error {
	channel, mapped := b.Config.Channels[m.Channel]
	if !mapped || m.BotID != "" || m.User == "" || m.User == b.BotUser || m.TS == "" || (m.SubType != "" && m.SubType != "thread_broadcast") {
		return nil
	}
	text := ToBus(m.Text, b.Config.Users)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, err := b.Store.SlackLinkByTS(ctx, m.Channel, m.TS); !errors.Is(err, bus.ErrNotFound) {
		return err
	}
	in := bus.PostInput{Channel: channel, Author: b.Config.Users[m.User], Text: text, IdempotencyKey: "slack:" + m.Channel + ":" + m.TS}
	if in.Author == "" {
		in.Author = UnmappedActor(m.User)
		if name, err := b.API.UserName(ctx, m.User); err == nil {
			in.AuthorName = name
		}
	}
	if m.ThreadTS != "" && m.ThreadTS != m.TS {
		parent, err := b.Store.SlackLinkByTS(ctx, m.Channel, m.ThreadTS)
		switch {
		case err == nil:
			thread, err := b.Store.Read(ctx, bus.ReadFilter{Thread: parent.Message, Limit: 1})
			if err != nil {
				return err
			}
			in.Re = thread[0].ID
		case !errors.Is(err, bus.ErrNotFound):
			return err
		}
	}
	actors, err := b.Store.Actors(ctx)
	if err != nil {
		return err
	}
	if in.Mentions, err = bus.ResolveKnownMentions(in.Author, text, actors); err != nil {
		return err
	}
	posted, err := b.Store.Post(ctx, in)
	if err != nil {
		return fmt.Errorf("slack %s/%s: %w", m.Channel, m.TS, err)
	}
	return b.Store.LinkSlack(ctx, bus.SlackLink{Message: posted.Message.ID, Channel: m.Channel, TS: m.TS, Origin: bus.SlackOriginSlack})
}

func (b *Bridge) Outbound(ctx context.Context, after, through int64) error {
	channels, actors := invert(b.Config.Channels), invert(b.Config.Users)
	for after < through {
		messages, err := b.Store.Read(ctx, bus.ReadFilter{After: after, Before: through + 1, Limit: 500})
		if err != nil || len(messages) == 0 {
			return err
		}
		for _, m := range messages {
			if channel, mapped := channels[m.Channel]; mapped {
				if err := b.send(ctx, m, channel, actors); err != nil {
					return err
				}
			}
			after = m.ID
		}
	}
	return nil
}

func (b *Bridge) send(ctx context.Context, m bus.Message, channel string, actors map[string]string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, err := b.Store.SlackLinkByMessage(ctx, m.ID); !errors.Is(err, bus.ErrNotFound) {
		return err
	}
	thread := ""
	if m.Re != 0 {
		root, err := b.Store.SlackLinkByMessage(ctx, m.Re)
		if err != nil && !errors.Is(err, bus.ErrNotFound) {
			return err
		}
		if err == nil && root.Channel == channel {
			thread = root.TS
		}
	}
	username := m.Author
	if b.Username != nil {
		username = b.Username(m.Author)
	}
	ts, err := b.API.PostMessage(ctx, channel, thread, username, ToSlack(m.Author, m.Text, actors))
	if err != nil {
		return fmt.Errorf("slack post of message %d: %w", m.ID, err)
	}
	return b.Store.LinkSlack(ctx, bus.SlackLink{Message: m.ID, Channel: channel, TS: ts, Origin: bus.SlackOriginBus})
}

func (b *Bridge) Cursor(ctx context.Context) (int64, error) {
	head, err := b.Store.Head(ctx)
	if err != nil {
		return 0, err
	}
	cursor := head
	for _, channel := range b.Config.Channels {
		recent, err := b.Store.Read(ctx, bus.ReadFilter{Channel: channel, Before: head + 1, Limit: catchUpWindow})
		if err != nil {
			return 0, err
		}
		for i := len(recent) - 1; i >= 0; i-- {
			_, err := b.Store.SlackLinkByMessage(ctx, recent[i].ID)
			if err == nil {
				cursor = min(cursor, recent[i].ID)
				break
			}
			if !errors.Is(err, bus.ErrNotFound) {
				return 0, err
			}
		}
	}
	return cursor, nil
}

func (b *Bridge) Sync(ctx context.Context, cursor int64) error {
	for {
		head, err := b.Store.Wait(ctx, cursor)
		if err == nil {
			err = b.Outbound(ctx, cursor, head)
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err == nil:
			cursor = head
			continue
		case b.Report != nil:
			b.Report(err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryDelay):
		}
	}
}
