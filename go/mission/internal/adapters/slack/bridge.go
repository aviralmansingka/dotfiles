package slack

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/mrkdwn"
)

type API interface {
	PostMessage(ctx context.Context, channel, threadTS, username, icon, text string) (ts string, err error)
	UpdateMessage(ctx context.Context, channel, ts, text string) error
	DeleteMessage(ctx context.Context, channel, ts string) error
	AddReaction(ctx context.Context, channel, ts, name string) error
	RemoveReaction(ctx context.Context, channel, ts, name string) error
	UploadFile(ctx context.Context, channel, threadTS, name string, data []byte) error
	DownloadFile(ctx context.Context, url string, limit int64) ([]byte, error)
	UserName(ctx context.Context, user string) (string, error)
	ChannelName(ctx context.Context, channel string) (string, error)
	BotReactions(ctx context.Context, channel, ts string) ([]string, error)
	SetStatus(ctx context.Context, channel, threadTS, status string) error
}

type File struct {
	Name string
	Size int64
	URL  string
}

type Message struct {
	Channel  string
	User     string
	BotID    string
	SubType  string
	Text     string
	TS       string
	ThreadTS string
	Files    []File
}

type Reaction struct {
	Channel string
	TS      string
	User    string
	Name    string
	Removed bool
}

type Bridge struct {
	Store     bus.Store
	API       API
	Config    Config
	BotUser   string
	Username  func(actor, name string) string
	Blob      func(ctx context.Context, a bus.Attachment) ([]byte, error)
	Report    func(error)
	Debug     func(format string, args ...any)
	Assistant bool

	mu      sync.Mutex
	names   sync.Map
	working map[workKey]workShown
}

const retryDelay = 5 * time.Second

const changeBatch = 500

func slackEmoji(busName string) string {
	switch busName {
	case "thumbs_up":
		return "+1"
	case "thumbs_down":
		return "-1"
	}
	return busName
}

func (b *Bridge) name(ctx context.Context) mrkdwn.Names {
	return func(id string) string {
		if id == "" {
			return ""
		}
		if v, ok := b.names.Load(id); ok {
			return v.(string)
		}
		var name string
		var err error
		switch id[:1] {
		case "U", "W":
			name, err = b.API.UserName(ctx, id)
		case "C", "G":
			name, err = b.API.ChannelName(ctx, id)
		}
		if err != nil || name == "" {
			return ""
		}
		b.names.Store(id, name)
		return name
	}
}

const codyAlias = "cody"

func (b *Bridge) busUsers() map[string]string {
	commander := b.Config.Commander()
	if commander == "" || b.BotUser == "" {
		return b.Config.Users
	}
	users := map[string]string{b.BotUser: commander}
	for id, actor := range b.Config.Users {
		users[id] = actor
	}
	return users
}

func (b *Bridge) slackUsers() map[string]string {
	return invert(b.busUsers())
}

func (b *Bridge) toBus(ctx context.Context, text string) string {
	text = mrkdwn.ToBus(text, b.busUsers(), b.name(ctx))
	if commander := b.Config.Commander(); commander != "" {
		text = mrkdwn.Alias(text, codyAlias, commander)
	}
	return text
}

func (b *Bridge) knowCommander(ctx context.Context, actors []bus.Actor) ([]bus.Actor, error) {
	commander := b.Config.Commander()
	if commander == "" || slices.ContainsFunc(actors, func(a bus.Actor) bool { return a.ID == commander }) {
		return actors, nil
	}
	if err := b.Store.RegisterActor(ctx, commander, ""); err != nil {
		return nil, err
	}
	return append(actors, bus.Actor{ID: commander}), nil
}

func (b *Bridge) Inbound(ctx context.Context, m Message) error {
	if _, mapped := b.Config.Channels[m.Channel]; !mapped || m.TS == "" {
		return nil
	}
	switch m.SubType {
	case "message_changed":
		return b.inboundEdit(ctx, m)
	case "message_deleted":
		return b.inboundDelete(ctx, m)
	case "", "thread_broadcast", "file_share":
		return b.inboundPost(ctx, m)
	}
	return nil
}

func (b *Bridge) fromSlack(m Message) bool {
	return m.BotID == "" && m.User != "" && m.User != b.BotUser
}

func (b *Bridge) inboundPost(ctx context.Context, m Message) error {
	if !b.fromSlack(m) {
		return nil
	}
	text := b.toBus(ctx, m.Text)
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, err := b.Store.SlackLinkByTS(ctx, m.Channel, m.TS); !errors.Is(err, bus.ErrNotFound) {
		return err
	}
	files, err := b.download(ctx, m)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		var names []string
		for _, f := range files {
			names = append(names, f.Name)
		}
		text = strings.Join(names, ", ")
	}
	if strings.TrimSpace(text) == "" {
		return nil
	}
	in := bus.PostInput{Channel: b.Config.Channels[m.Channel], Author: b.actor(m.User), Text: text, Attachments: files, IdempotencyKey: "slack:" + m.Channel + ":" + m.TS}
	if _, mapped := b.Config.Users[m.User]; !mapped {
		in.AuthorName = b.name(ctx)(m.User)
	}
	if m.ThreadTS != "" && m.ThreadTS != m.TS {
		parent, err := b.Store.SlackLinkByTS(ctx, m.Channel, m.ThreadTS)
		switch {
		case err == nil:
			thread, err := b.Store.Read(ctx, bus.ReadFilter{Thread: parent.Message, Limit: 1})
			if err != nil {
				return err
			}
			in.Re, in.Channel = thread[0].ID, thread[0].Channel
		case !errors.Is(err, bus.ErrNotFound):
			return err
		}
	}
	actors, err := b.Store.Actors(ctx)
	if err == nil {
		actors, err = b.knowCommander(ctx, actors)
	}
	if err != nil {
		return err
	}
	if in.Mentions, err = bus.ResolveKnownMentions(in.Channel, in.Author, text, actors); err != nil {
		return err
	}
	if _, mapped := b.Config.Users[m.User]; !mapped {
		in.Mentions = slices.DeleteFunc(in.Mentions, bus.IsAgent)
	}
	posted, err := b.Store.Post(ctx, in)
	if err != nil {
		return fmt.Errorf("slack %s/%s: %w", m.Channel, m.TS, err)
	}
	return b.Store.LinkSlack(ctx, bus.SlackLink{Message: posted.Message.ID, Channel: m.Channel, TS: m.TS, Origin: bus.SlackOriginSlack})
}

func (b *Bridge) download(ctx context.Context, m Message) ([]bus.AttachmentInput, error) {
	var out []bus.AttachmentInput
	for _, f := range m.Files {
		if len(out) == bus.MaxAttachments {
			b.debug("slack %s/%s: dropped %s, a message carries at most %d files", m.Channel, m.TS, f.Name, bus.MaxAttachments)
			continue
		}
		if f.Size > bus.MaxAttachmentSize {
			b.report(fmt.Errorf("slack %s/%s: %s is %d bytes; the limit is %d", m.Channel, m.TS, f.Name, f.Size, bus.MaxAttachmentSize))
			continue
		}
		data, err := b.API.DownloadFile(ctx, f.URL, bus.MaxAttachmentSize)
		if errors.Is(err, bus.ErrTooLarge) {
			b.report(fmt.Errorf("slack %s/%s: %s: %w", m.Channel, m.TS, f.Name, err))
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("slack %s/%s: download %s: %w", m.Channel, m.TS, f.Name, err)
		}
		out = append(out, bus.AttachmentInput{Name: f.Name, Data: data})
	}
	return out, nil
}

func (b *Bridge) linked(ctx context.Context, channel, ts string) (bus.Message, bool, error) {
	link, err := b.Store.SlackLinkByTS(ctx, channel, ts)
	if errors.Is(err, bus.ErrNotFound) || (err == nil && link.Origin != bus.SlackOriginSlack) {
		return bus.Message{}, false, nil
	}
	if err != nil {
		return bus.Message{}, false, err
	}
	msg, err := b.message(ctx, link.Message)
	return msg, err == nil && msg.DeletedAt == nil, err
}

func (b *Bridge) inboundEdit(ctx context.Context, m Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	msg, ok, err := b.linked(ctx, m.Channel, m.TS)
	if err != nil || !ok {
		return err
	}
	text := b.toBus(ctx, m.Text)
	if strings.TrimSpace(text) == "" || text == msg.Text {
		return nil
	}
	if _, err := b.Store.Edit(ctx, msg.Author, msg.ID, text, bus.AnyRevision); err != nil {
		return fmt.Errorf("slack edit %s/%s: %w", m.Channel, m.TS, err)
	}
	return nil
}

func (b *Bridge) inboundDelete(ctx context.Context, m Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	msg, ok, err := b.linked(ctx, m.Channel, m.TS)
	if err != nil || !ok {
		return err
	}
	if _, err := b.Store.Delete(ctx, msg.Author, msg.ID); err != nil {
		return fmt.Errorf("slack delete %s/%s: %w", m.Channel, m.TS, err)
	}
	return nil
}

func (b *Bridge) InboundReaction(ctx context.Context, r Reaction) error {
	if _, mapped := b.Config.Channels[r.Channel]; !mapped || r.User == "" || r.User == b.BotUser {
		return nil
	}
	emoji, err := bus.NormalizeEmoji(r.Name)
	if err != nil {
		b.debug("slack %s/%s: ignored :%s:, which the bus does not carry", r.Channel, r.TS, r.Name)
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	link, err := b.Store.SlackLinkByTS(ctx, r.Channel, r.TS)
	if errors.Is(err, bus.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := b.Store.React(ctx, b.actor(r.User), link.Message, emoji, r.Removed); err != nil {
		return fmt.Errorf("slack reaction %s/%s: %w", r.Channel, r.TS, err)
	}
	return nil
}

func (b *Bridge) actor(user string) string {
	if actor, ok := b.Config.Users[user]; ok {
		return actor
	}
	return mrkdwn.UnmappedActor(user)
}

func (b *Bridge) slackSide(actor string) bool {
	if strings.HasPrefix(actor, "slack.") {
		return true
	}
	for _, a := range b.Config.Users {
		if a == actor {
			return true
		}
	}
	return false
}

func (b *Bridge) message(ctx context.Context, id int64) (bus.Message, error) {
	ms, err := b.Store.Read(ctx, bus.ReadFilter{After: id - 1, Before: id + 1, Limit: 1})
	if err != nil {
		return bus.Message{}, err
	}
	if len(ms) == 0 || ms[0].ID != id {
		return bus.Message{}, fmt.Errorf("%w: message %d", bus.ErrNotFound, id)
	}
	return ms[0], nil
}

func (b *Bridge) Outbound(ctx context.Context, after, through int64) error {
	for after < through {
		changes, err := b.Store.Changes(ctx, after, changeBatch)
		if err != nil || len(changes) == 0 {
			return err
		}
		for _, c := range changes {
			if c.Seq > through {
				return nil
			}
			if err := b.apply(ctx, c); err != nil {
				return err
			}
			if c.Kind == "typing" || c.Kind == "post" {
				if err := b.Working(ctx); err != nil {
					b.report(fmt.Errorf("slack working status: %w", err))
				}
			}
			if err := b.Store.SetSlackCursor(ctx, c.Seq); err != nil {
				return err
			}
			after = c.Seq
		}
	}
	return nil
}

func (b *Bridge) apply(ctx context.Context, c bus.Change) error {
	msg, err := b.message(ctx, c.Message)
	if errors.Is(err, bus.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	channel, mapped := b.Config.slackChannel(msg.Channel)
	if !mapped {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if c.Kind == "post" {
		return b.send(ctx, msg, channel)
	}
	link, err := b.Store.SlackLinkByMessage(ctx, msg.ID)
	if errors.Is(err, bus.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case c.Kind == "edit" && link.Origin == bus.SlackOriginBus && msg.DeletedAt == nil:
		err = b.API.UpdateMessage(ctx, link.Channel, link.TS, mrkdwn.ToSlack(msg.Author, bus.ShortenCrewMentions(msg.Channel, msg.Author, msg.Text, msg.Mentions), b.slackUsers()))
	case c.Kind == "delete" && link.Origin == bus.SlackOriginBus:
		err = b.API.DeleteMessage(ctx, link.Channel, link.TS)
	case c.Kind == "react" && !b.slackSide(c.Actor):
		err = b.mirrorReactions(ctx, msg, link)
	}
	if err != nil {
		return fmt.Errorf("slack %s of message %d: %w", c.Kind, msg.ID, err)
	}
	return nil
}

func (b *Bridge) mirrorReactions(ctx context.Context, msg bus.Message, link bus.SlackLink) error {
	want := map[string]bool{}
	for emoji, actors := range msg.Reactions {
		if slices.ContainsFunc(actors, func(a string) bool { return !b.slackSide(a) && !(emoji == workingReaction && bus.IsAgent(a)) }) {
			want[slackEmoji(emoji)] = true
		}
	}
	have, err := b.API.BotReactions(ctx, link.Channel, link.TS)
	if err != nil {
		return err
	}
	for _, name := range have {
		if !want[name] && !b.marking(link.Channel, link.TS, name) {
			if err := b.API.RemoveReaction(ctx, link.Channel, link.TS, name); err != nil {
				return err
			}
		}
	}
	for name := range want {
		if !slices.Contains(have, name) {
			if err := b.API.AddReaction(ctx, link.Channel, link.TS, name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *Bridge) send(ctx context.Context, m bus.Message, channel string) error {
	if _, err := b.Store.SlackLinkByMessage(ctx, m.ID); !errors.Is(err, bus.ErrNotFound) {
		return err
	}
	if m.DeletedAt != nil {
		return nil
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
	name := m.Author
	if short, crew := bus.CrewShort(m.Channel, m.Author); crew {
		name = short
	}
	username, icon := name, Icon(m.Author)
	if b.Username != nil {
		username = b.Username(m.Author, name)
	}
	if b.BotUser != "" && m.Author == b.Config.Commander() {
		username, icon = "", ""
	}
	ts, err := b.API.PostMessage(ctx, channel, thread, username, icon, mrkdwn.ToSlack(m.Author, bus.ShortenCrewMentions(m.Channel, m.Author, m.Text, m.Mentions), b.slackUsers()))
	if err != nil {
		return fmt.Errorf("slack post of message %d: %w", m.ID, err)
	}
	if err := b.Store.LinkSlack(ctx, bus.SlackLink{Message: m.ID, Channel: channel, TS: ts, Origin: bus.SlackOriginBus}); err != nil {
		return err
	}
	if thread == "" {
		thread = ts
	}
	for _, a := range m.Attachments {
		if b.Blob == nil {
			break
		}
		data, err := b.Blob(ctx, a)
		if err == nil {
			err = b.API.UploadFile(ctx, channel, thread, a.Name, data)
		}
		if err != nil {
			b.report(fmt.Errorf("slack upload of %s on message %d: %w", a.Name, m.ID, err))
		}
	}
	return nil
}

func (b *Bridge) Cursor(ctx context.Context) (int64, error) {
	seq, err := b.Store.SlackCursor(ctx)
	if errors.Is(err, bus.ErrNotFound) {
		return b.Store.Rev(ctx)
	}
	return seq, err
}

func (b *Bridge) Sync(ctx context.Context, cursor int64) error {
	go b.expire(ctx)
	for {
		rev, err := b.Store.WaitRev(ctx, cursor)
		if err == nil {
			err = b.Outbound(ctx, cursor, rev)
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err == nil:
			cursor = rev
			continue
		}
		b.report(err)
		if seq, cerr := b.Store.SlackCursor(ctx); cerr == nil {
			cursor = seq
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryDelay):
		}
	}
}

func (b *Bridge) expire(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if b.busy() {
				if err := b.Working(ctx); err != nil {
					b.report(fmt.Errorf("slack working status: %w", err))
				}
			}
		}
	}
}

func (b *Bridge) report(err error) {
	if b.Report != nil {
		b.Report(err)
	}
}

func (b *Bridge) debug(format string, args ...any) {
	if b.Debug != nil {
		b.Debug(format, args...)
	}
}
