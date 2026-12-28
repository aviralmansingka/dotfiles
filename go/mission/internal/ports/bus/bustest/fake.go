package bustest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

type Fake struct {
	bus.Store
	mu        sync.Mutex
	messages  []bus.Message
	payloads  map[int64]string
	actors    []bus.Actor
	files     int64
	rev       int64
	schedules []bus.Schedule
	sending   sync.Mutex
	links     []bus.SlackLink
	typers    []bus.Typer
	cursor    *int64
}

func NewFake() *Fake { return &Fake{payloads: map[int64]string{}} }

func (f *Fake) Messages() []bus.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]bus.Message, len(f.messages))
	for i, m := range f.messages {
		out[i] = clone(m)
	}
	return out
}

func clone(m bus.Message) bus.Message {
	m.Labels = maps.Clone(m.Labels)
	m.Mentions = slices.Clone(m.Mentions)
	m.Attachments = slices.Clone(m.Attachments)
	if m.Reactions != nil {
		r := make(map[string][]string, len(m.Reactions))
		for k, v := range m.Reactions {
			r[k] = slices.Clone(v)
		}
		m.Reactions = r
	}
	return m
}

func (f *Fake) React(_ context.Context, actor string, id int64, emoji string, remove bool) (bus.Message, error) {
	if err := bus.ValidActor(actor); err != nil {
		return bus.Message{}, err
	}
	name, err := bus.NormalizeEmoji(emoji)
	if err != nil {
		return bus.Message{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.find(id); !ok {
		return bus.Message{}, fmt.Errorf("%w: message %d", bus.ErrNotFound, id)
	}
	m := &f.messages[id-1]
	if m.DeletedAt != nil {
		return bus.Message{}, fmt.Errorf("%w: message %d is deleted", bus.ErrInvalid, id)
	}
	actors := m.Reactions[name]
	has := slices.Contains(actors, actor)
	switch {
	case remove && has:
		actors = slices.DeleteFunc(actors, func(a string) bool { return a == actor })
		f.rev++
	case !remove && !has:
		actors = append(actors, actor)
		f.rev++
	}
	if m.Reactions == nil {
		m.Reactions = map[string][]string{}
	}
	m.Reactions[name] = actors
	if len(actors) == 0 {
		delete(m.Reactions, name)
	}
	if len(m.Reactions) == 0 {
		m.Reactions = nil
	}
	return clone(*m), nil
}

func (f *Fake) Label(_ context.Context, actor string, id int64, label string, on bool) (bus.Message, error) {
	if err := bus.ValidActor(actor); err != nil {
		return bus.Message{}, err
	}
	key, value, err := bus.ParseLabel(label)
	if err != nil {
		return bus.Message{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.find(id); !ok {
		return bus.Message{}, fmt.Errorf("%w: message %d", bus.ErrNotFound, id)
	}
	m := &f.messages[id-1]
	if m.DeletedAt != nil {
		return bus.Message{}, fmt.Errorf("%w: message %d is deleted", bus.ErrInvalid, id)
	}
	old, has := m.Labels[key]
	switch {
	case on && (!has || old != value):
		if m.Labels == nil {
			m.Labels = map[string]string{}
		}
		m.Labels[key] = value
		f.rev++
	case !on && has:
		delete(m.Labels, key)
		if len(m.Labels) == 0 {
			m.Labels = nil
		}
		f.rev++
	}
	return clone(*m), nil
}

func (f *Fake) Rev(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rev, nil
}

func (f *Fake) own(actor string, id int64) (*bus.Message, error) {
	if err := bus.ValidActor(actor); err != nil {
		return nil, err
	}
	if _, ok := f.find(id); !ok {
		return nil, fmt.Errorf("%w: message %d", bus.ErrNotFound, id)
	}
	m := &f.messages[id-1]
	if m.Author != actor {
		return nil, fmt.Errorf("%w: message %d is by %s, not %s", bus.ErrForbidden, id, m.Author, actor)
	}
	if m.DeletedAt != nil {
		return nil, fmt.Errorf("%w: message %d is deleted", bus.ErrInvalid, id)
	}
	return m, nil
}

func (f *Fake) Edit(_ context.Context, actor string, id int64, text string, ifRevision int64) (bus.Message, error) {
	if strings.TrimSpace(text) == "" {
		return bus.Message{}, fmt.Errorf("%w: empty text", bus.ErrInvalid)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.own(actor, id)
	if err != nil {
		return bus.Message{}, err
	}
	if ifRevision != bus.AnyRevision && ifRevision != m.Revision {
		return bus.Message{}, fmt.Errorf("%w: message %d is at revision %d, not %d", bus.ErrConflict, id, m.Revision, ifRevision)
	}
	mentions, err := bus.ResolveMentions(m.Channel, actor, text, f.actors)
	if err != nil {
		return bus.Message{}, err
	}
	slices.Sort(mentions)
	at := time.Now().UTC()
	m.Text, m.Mentions, m.EditedAt = text, mentions, &at
	m.Revision++
	f.rev++
	return clone(*m), nil
}

func (f *Fake) Delete(_ context.Context, actor string, id int64) (bus.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.own(actor, id)
	if err != nil {
		return bus.Message{}, err
	}
	at := time.Now().UTC()
	m.Text, m.Mentions, m.Attachments, m.DeletedAt = "", nil, nil, &at
	f.rev++
	return clone(*m), nil
}

func (f *Fake) find(id int64) (bus.Message, bool) {
	if id < 1 || int(id) > len(f.messages) {
		return bus.Message{}, false
	}
	return f.messages[id-1], true
}

func (f *Fake) touch(id, name string, at time.Time) {
	if i := slices.IndexFunc(f.actors, func(a bus.Actor) bool { return a.ID == id }); i >= 0 {
		f.actors[i].LastSeen = at
		if name != "" {
			f.actors[i].Name = name
		}
		return
	}
	f.actors = append(f.actors, bus.Actor{ID: id, Name: name, FirstSeen: at, LastSeen: at})
}

func (f *Fake) RegisterActor(_ context.Context, id, name string) error {
	if err := bus.ValidActor(id); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.touch(id, name, time.Now().UTC())
	return nil
}

func (f *Fake) known(actor string) bool {
	return slices.ContainsFunc(f.actors, func(a bus.Actor) bool { return a.ID == actor })
}

func (f *Fake) Post(_ context.Context, in bus.PostInput) (bus.PostResult, error) {
	if err := bus.ValidActor(in.Author); err != nil {
		return bus.PostResult{}, err
	}
	if strings.TrimSpace(in.Text) == "" {
		return bus.PostResult{}, fmt.Errorf("%w: empty text", bus.ErrInvalid)
	}
	if in.Channel != "" {
		if err := bus.ValidChannel(in.Channel); err != nil {
			return bus.PostResult{}, err
		}
	}
	if in.Re < 0 || in.ReplyTo < 0 {
		return bus.PostResult{}, fmt.Errorf("%w: negative message id", bus.ErrInvalid)
	}
	if err := bus.ValidLabels(in.Labels, in.Reserved); err != nil {
		return bus.PostResult{}, err
	}
	for _, a := range in.Mentions {
		if err := bus.ValidActor(a); err != nil {
			return bus.PostResult{}, err
		}
	}
	files, err := bus.PrepareAttachments(in.Attachments)
	if err != nil {
		return bus.PostResult{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	channel := in.Channel
	if in.Re != 0 {
		root, ok := f.find(in.Re)
		if !ok {
			return bus.PostResult{}, fmt.Errorf("%w: message %d", bus.ErrNotFound, in.Re)
		}
		if root.Re != 0 {
			return bus.PostResult{}, fmt.Errorf("%w: message %d is not a thread root", bus.ErrInvalid, in.Re)
		}
		if channel != "" && channel != root.Channel {
			return bus.PostResult{}, fmt.Errorf("%w: thread %d is in channel %q, not %q", bus.ErrInvalid, in.Re, root.Channel, channel)
		}
		channel = root.Channel
	}
	if channel == "" {
		return bus.PostResult{}, fmt.Errorf("%w: a root message needs a channel", bus.ErrInvalid)
	}
	payload := bus.PayloadKey(channel, in.Re, in.Text, files)
	if in.IdempotencyKey != "" {
		for _, m := range f.messages {
			if m.Author == in.Author && m.IdempotencyKey == in.IdempotencyKey {
				if f.payloads[m.ID] != payload {
					return bus.PostResult{}, &bus.IdempotencyConflict{OriginalID: m.ID}
				}
				return bus.PostResult{Message: clone(m), Duplicate: true}, nil
			}
		}
	}
	if in.ReplyTo != 0 {
		if _, ok := f.find(in.ReplyTo); !ok {
			return bus.PostResult{}, fmt.Errorf("%w: message %d", bus.ErrNotFound, in.ReplyTo)
		}
	}
	var mentions []string
	for _, a := range in.Mentions {
		if !f.known(a) {
			return bus.PostResult{}, fmt.Errorf("%w: @%s", bus.ErrUnknownMention, a)
		}
		if !slices.Contains(mentions, a) {
			mentions = append(mentions, a)
		}
	}
	at := time.Now().UTC()
	f.touch(in.Author, in.AuthorName, at)
	slices.Sort(mentions)
	m := bus.Message{ID: int64(len(f.messages) + 1), Channel: channel, Re: in.Re, ReplyTo: in.ReplyTo, Author: in.Author, Text: in.Text,
		Labels: maps.Clone(in.Labels), Mentions: mentions, IdempotencyKey: in.IdempotencyKey, CreatedAt: at}
	if len(m.Labels) == 0 {
		m.Labels = nil
	}
	for i := range files {
		f.files++
		files[i].ID = f.files
	}
	if len(files) > 0 {
		m.Attachments = files
	}
	f.messages = append(f.messages, m)
	f.typers = slices.DeleteFunc(f.typers, func(t bus.Typer) bool {
		return t.Actor == in.Author && t.Channel == channel && t.Thread == in.Re
	})
	f.payloads[m.ID] = payload
	f.rev++
	return bus.PostResult{Message: clone(m)}, nil
}

func (f *Fake) Hold(context.Context, string, int64, string) error { return nil }

func (f *Fake) Addressee(context.Context, string, string, int64) (string, error) { return "", nil }

func (f *Fake) Read(_ context.Context, r bus.ReadFilter) ([]bus.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	root := int64(0)
	if r.Thread != 0 {
		m, ok := f.find(r.Thread)
		if !ok {
			return nil, fmt.Errorf("%w: message %d", bus.ErrNotFound, r.Thread)
		}
		root = m.ID
		if m.Re != 0 {
			root = m.Re
		}
	}
	prefix := strings.TrimSuffix(r.Prefix, "/")
	var out []bus.Message
	for _, m := range f.messages {
		switch {
		case r.Channel != "" && m.Channel != r.Channel,
			prefix != "" && m.Channel != prefix && !strings.HasPrefix(m.Channel, prefix+"/"),
			root != 0 && m.ID != root && m.Re != root,
			r.Author != "" && m.Author != r.Author,
			r.Text != "" && !strings.Contains(m.Text, r.Text),
			r.After > 0 && m.ID <= r.After,
			r.Before > 0 && m.ID >= r.Before:
			continue
		}
		matches := true
		for _, k := range r.LabelKeys {
			_, has := m.Labels[k]
			matches = matches && has
		}
		for k, v := range r.Labels {
			got, has := m.Labels[k]
			matches = matches && has && got == v
		}
		if matches {
			out = append(out, clone(m))
		}
	}
	if r.Limit > 0 && len(out) > r.Limit {
		if r.Before > 0 && r.After <= 0 {
			out = out[len(out)-r.Limit:]
		} else {
			out = out[:r.Limit]
		}
	}
	return out, nil
}

func (f *Fake) CreateChannel(_ context.Context, channel string, _ bool, actor string) error {
	if err := bus.ValidChannel(channel); err != nil {
		return err
	}
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.known(actor) {
		at := time.Now().UTC()
		f.actors = append(f.actors, bus.Actor{ID: actor, FirstSeen: at, LastSeen: at})
	}
	return nil
}

func (f *Fake) Actors(context.Context) ([]bus.Actor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.actors), nil
}

func (f *Fake) LinkSlack(_ context.Context, l bus.SlackLink) error {
	if err := bus.ValidSlackLink(l); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.find(l.Message); !ok {
		return fmt.Errorf("%w: message %d", bus.ErrNotFound, l.Message)
	}
	for _, old := range f.links {
		if old == l {
			return nil
		}
		if old.Message == l.Message || old.Channel == l.Channel && old.TS == l.TS {
			return fmt.Errorf("%w: slack link %+v conflicts with %+v", bus.ErrInvalid, l, old)
		}
	}
	f.links = append(f.links, l)
	return nil
}

func (f *Fake) SlackLinkByTS(_ context.Context, channel, ts string) (bus.SlackLink, error) {
	return f.link(func(l bus.SlackLink) bool { return l.Channel == channel && l.TS == ts })
}

func (f *Fake) SlackLinkByMessage(_ context.Context, id int64) (bus.SlackLink, error) {
	return f.link(func(l bus.SlackLink) bool { return l.Message == id })
}

func (f *Fake) link(match func(bus.SlackLink) bool) (bus.SlackLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := slices.IndexFunc(f.links, match); i >= 0 {
		return f.links[i], nil
	}
	return bus.SlackLink{}, fmt.Errorf("%w: slack link", bus.ErrNotFound)
}

func (f *Fake) Typing(_ context.Context, actor, channel string, thread int64) error {
	if err := bus.ValidTyping(actor, channel, thread); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	f.typers = slices.DeleteFunc(f.typers, func(t bus.Typer) bool {
		return !t.Until.After(now) || t.Actor == actor && t.Channel == channel && t.Thread == thread
	})
	f.typers = append(f.typers, bus.Typer{Actor: actor, Channel: channel, Thread: thread, Until: now.Add(bus.TypingTTL)})
	f.rev++
	return nil
}

func (f *Fake) Typers(context.Context) ([]bus.Typer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	var out []bus.Typer
	for _, t := range f.typers {
		if t.Until.After(now) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *Fake) SlackCursor(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cursor == nil {
		return 0, fmt.Errorf("%w: slack cursor", bus.ErrNotFound)
	}
	return *f.cursor, nil
}

func (f *Fake) SetSlackCursor(_ context.Context, seq int64) error {
	if seq < 0 {
		return fmt.Errorf("%w: slack cursor %d", bus.ErrInvalid, seq)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cursor == nil || seq > *f.cursor {
		f.cursor = &seq
	}
	return nil
}

func (f *Fake) Follow(context.Context, string, bus.FollowTarget) error { return nil }

func (f *Fake) Unfollow(context.Context, string, bus.FollowTarget) error { return nil }
