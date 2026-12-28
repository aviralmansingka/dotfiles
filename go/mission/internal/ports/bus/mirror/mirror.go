package mirror

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

type Item struct {
	Key        string
	Parent     string
	Channel    string
	Author     string
	AuthorName string
	Text       string
	Labels     map[string]string
	Managed    []string
}

type Mirror struct {
	Store  bus.Store
	Links  bus.Links
	System string
	Actor  string
}

const changeBatch = 500

func (m *Mirror) Upsert(ctx context.Context, it Item) (bus.Message, error) {
	link, err := m.Links.LinkByKey(ctx, m.System, it.Key)
	if errors.Is(err, bus.ErrNotFound) {
		return m.create(ctx, it)
	}
	if err != nil {
		return bus.Message{}, err
	}
	msg, err := m.Message(ctx, link.Message)
	if err != nil || msg.DeletedAt != nil {
		return msg, err
	}
	if link.Origin == bus.LinkOriginRemote && strings.TrimSpace(it.Text) != "" && msg.Text != it.Text {
		if msg, err = m.Store.Edit(ctx, msg.Author, msg.ID, it.Text, bus.AnyRevision); err != nil {
			return msg, fmt.Errorf("%s %s: edit: %w", m.System, it.Key, err)
		}
	}
	return m.label(ctx, msg, it)
}

func (m *Mirror) create(ctx context.Context, it Item) (bus.Message, error) {
	if strings.TrimSpace(it.Text) == "" {
		return bus.Message{}, nil
	}
	in := bus.PostInput{Channel: it.Channel, Author: it.Author, AuthorName: it.AuthorName, Text: it.Text, Labels: it.Labels,
		IdempotencyKey: m.System + ":" + it.Key, Mirrored: true}
	if it.Parent != "" {
		parent, err := m.Links.LinkByKey(ctx, m.System, it.Parent)
		if err != nil {
			return bus.Message{}, fmt.Errorf("%s %s: parent %s: %w", m.System, it.Key, it.Parent, err)
		}
		root, err := m.Message(ctx, parent.Message)
		if err != nil {
			return bus.Message{}, err
		}
		in.Channel, in.Re = root.Channel, root.ID
		if root.Re != 0 {
			in.Re = root.Re
		}
	}
	actors, err := m.Store.Actors(ctx)
	if err != nil {
		return bus.Message{}, err
	}
	if in.Mentions, err = bus.ResolveKnownMentions(in.Channel, in.Author, in.Text, actors); err != nil {
		return bus.Message{}, err
	}
	var id int64
	posted, err := m.Store.Post(ctx, in)
	var conflict *bus.IdempotencyConflict
	switch {
	case errors.As(err, &conflict):
		id = conflict.OriginalID
	case err != nil:
		return bus.Message{}, fmt.Errorf("%s %s: %w", m.System, it.Key, err)
	default:
		id = posted.Message.ID
	}
	if err := m.Links.PutLink(ctx, bus.Link{System: m.System, Key: it.Key, Message: id, Origin: bus.LinkOriginRemote}); err != nil {
		return bus.Message{}, err
	}
	if conflict != nil {
		return m.Upsert(ctx, it)
	}
	return posted.Message, nil
}

func managed(key string, prefixes []string) bool {
	for _, p := range prefixes {
		if key == p || (strings.HasSuffix(p, ".") && strings.HasPrefix(key, p)) {
			return true
		}
	}
	return false
}

func (m *Mirror) label(ctx context.Context, msg bus.Message, it Item) (bus.Message, error) {
	var err error
	for _, k := range slices.Sorted(maps.Keys(msg.Labels)) {
		if _, keep := it.Labels[k]; keep || !managed(k, it.Managed) {
			continue
		}
		if msg, err = m.Store.Label(ctx, m.Actor, msg.ID, k, false); err != nil {
			return msg, fmt.Errorf("%s %s: unlabel %s: %w", m.System, it.Key, k, err)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(it.Labels)) {
		v := it.Labels[k]
		if have, ok := msg.Labels[k]; (ok && have == v) || !managed(k, it.Managed) {
			continue
		}
		if msg, err = m.Store.Label(ctx, m.Actor, msg.ID, k+"="+v, true); err != nil {
			return msg, fmt.Errorf("%s %s: label %s: %w", m.System, it.Key, k, err)
		}
	}
	return msg, nil
}

func (m *Mirror) Prune(ctx context.Context, root string, keep map[string]bool) error {
	link, err := m.Links.LinkByKey(ctx, m.System, root)
	if errors.Is(err, bus.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	thread, err := m.Store.Read(ctx, bus.ReadFilter{Thread: link.Message})
	if err != nil {
		return err
	}
	for _, msg := range thread {
		if msg.ID == link.Message || msg.DeletedAt != nil {
			continue
		}
		l, err := m.Links.LinkByMessage(ctx, m.System, msg.ID)
		if errors.Is(err, bus.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if l.Origin != bus.LinkOriginRemote || !strings.HasPrefix(l.Key, root+"/") || keep[l.Key] {
			continue
		}
		if _, err := m.Store.Delete(ctx, msg.Author, msg.ID); err != nil {
			return fmt.Errorf("%s %s: delete: %w", m.System, l.Key, err)
		}
	}
	return nil
}

func (m *Mirror) Message(ctx context.Context, id int64) (bus.Message, error) {
	ms, err := m.Store.Read(ctx, bus.ReadFilter{After: id - 1, Before: id + 1, Limit: 1})
	if err != nil {
		return bus.Message{}, err
	}
	if len(ms) == 0 || ms[0].ID != id {
		return bus.Message{}, fmt.Errorf("%w: message %d", bus.ErrNotFound, id)
	}
	return ms[0], nil
}

func (m *Mirror) Changes(ctx context.Context, apply func(bus.Change, bus.Message) error) error {
	raw, err := m.Links.SyncCursor(ctx, m.System, "bus")
	var after int64
	switch {
	case errors.Is(err, bus.ErrNotFound):
		if after, err = m.Store.Rev(ctx); err != nil {
			return err
		}
		return m.Links.SetSyncCursor(ctx, m.System, "bus", strconv.FormatInt(after, 10))
	case err != nil:
		return err
	}
	if after, err = strconv.ParseInt(raw, 10, 64); err != nil {
		return fmt.Errorf("%s bus cursor %q: %w", m.System, raw, err)
	}
	for {
		changes, err := m.Store.Changes(ctx, after, changeBatch)
		if err != nil || len(changes) == 0 {
			return err
		}
		for _, c := range changes {
			msg, err := m.Message(ctx, c.Message)
			if err == nil {
				err = apply(c, msg)
			} else if errors.Is(err, bus.ErrNotFound) {
				err = nil
			}
			if err != nil {
				return err
			}
			after = c.Seq
			if err := m.Links.SetSyncCursor(ctx, m.System, "bus", strconv.FormatInt(after, 10)); err != nil {
				return err
			}
		}
	}
}

func (m *Mirror) Root(ctx context.Context, msg bus.Message) (bus.Link, bool, error) {
	if msg.Re == 0 {
		return bus.Link{}, false, nil
	}
	l, err := m.Links.LinkByMessage(ctx, m.System, msg.Re)
	if errors.Is(err, bus.ErrNotFound) {
		return l, false, nil
	}
	return l, err == nil, err
}

func (m *Mirror) Linked(ctx context.Context, id int64) (bool, error) {
	_, err := m.Links.LinkByMessage(ctx, m.System, id)
	if errors.Is(err, bus.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

var (
	mentionRe = regexp.MustCompile(`(^|[^A-Za-z0-9._/@` + "`" + `-])@([A-Za-z0-9][A-Za-z0-9._-]*)`)
	invalidRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

func Mentions(text string, users map[string]string) string {
	var b strings.Builder
	for i, part := range strings.Split(text, "```") {
		if i > 0 {
			b.WriteString("```")
		}
		if i%2 == 1 {
			b.WriteString(part)
			continue
		}
		for j, span := range strings.Split(part, "`") {
			if j > 0 {
				b.WriteString("`")
			}
			if j%2 == 1 {
				b.WriteString(span)
				continue
			}
			b.WriteString(mentionRe.ReplaceAllStringFunc(span, func(match string) string {
				sub := mentionRe.FindStringSubmatch(match)
				token := strings.TrimRight(sub[2], ".-_")
				rest := sub[2][len(token):]
				if actor, ok := users[token]; ok {
					return sub[1] + "@" + actor + rest
				}
				return sub[1] + "`@" + token + "`" + rest
			}))
		}
	}
	return b.String()
}

func Name(s string) string {
	s = strings.Trim(invalidRe.ReplaceAllString(s, "-"), "-._")
	if s == "" {
		return "unknown"
	}
	return s
}

func Value(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func Actor(prefix, user string, users map[string]string) string {
	if actor, ok := users[user]; ok {
		return actor
	}
	return prefix + "." + Name(user)
}

func (m *Mirror) Register(ctx context.Context, users map[string]string) error {
	known, err := m.Store.Actors(ctx)
	if err != nil {
		return err
	}
	for _, actor := range users {
		if !slices.ContainsFunc(known, func(a bus.Actor) bool { return a.ID == actor }) {
			if err := m.Store.RegisterActor(ctx, actor, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func Person(actor string) bool {
	if bus.IsAgent(actor) {
		return false
	}
	for _, system := range []string{"github", "linear"} {
		if actor == system || strings.HasPrefix(actor, system+".") {
			return false
		}
	}
	return true
}
