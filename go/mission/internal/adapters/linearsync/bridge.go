package linearsync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/mirror"
)

const (
	System = "linear"
	Bot    = "linear"

	commentGrace = 2 * time.Minute
)

var rootLabels = []string{"issue", "state", "priority", "project", "tag.", "assignee."}

var linearEmoji = map[string]string{
	"thumbs_up":        "+1",
	"heart":            "heart",
	"eyes":             "eyes",
	"white_check_mark": "white_check_mark",
	"tada":             "tada",
	"smile":            "smile",
}

type Bridge struct {
	Store  bus.Store
	Links  bus.Links
	API    API
	Config Config
	Now    func() time.Time
	Report func(error)

	teamIDs map[string]string
}

func (b *Bridge) mirror() *mirror.Mirror {
	return &mirror.Mirror{Store: b.Store, Links: b.Links, System: System, Actor: Bot}
}

func (b *Bridge) Run(ctx context.Context) error {
	for {
		if err := b.Once(ctx); err != nil && ctx.Err() == nil && b.Report != nil {
			b.Report(err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(b.Config.Interval):
		}
	}
}

func (b *Bridge) Once(ctx context.Context) error {
	if err := b.mirror().Register(ctx, b.Config.Users); err != nil {
		return err
	}
	var errs []error
	for _, team := range b.Config.teams() {
		errs = append(errs, b.poll(ctx, team))
	}
	errs = append(errs, b.Outbound(ctx))
	return errors.Join(errs...)
}

func (b *Bridge) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Bridge) poll(ctx context.Context, team string) error {
	cursor := "since:" + team
	since := b.now().Add(-b.Config.Backfill)
	raw, err := b.Links.SyncCursor(ctx, System, cursor)
	switch {
	case err == nil:
		if since, err = time.Parse(time.RFC3339Nano, raw); err != nil {
			return fmt.Errorf("linear cursor %s: %w", cursor, err)
		}
	case !errors.Is(err, bus.ErrNotFound):
		return err
	}
	issues, err := b.API.Issues(ctx, team, since.Add(-commentGrace))
	if err != nil {
		return err
	}
	var errs []error
	latest := since
	for _, is := range issues {
		errs = append(errs, b.syncIssue(ctx, is))
		if is.UpdatedAt.After(latest) {
			latest = is.UpdatedAt
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return b.Links.SetSyncCursor(ctx, System, cursor, latest.UTC().Format(time.RFC3339Nano))
}

func (b *Bridge) actor(u *User) (string, string) {
	if u == nil {
		return Bot, ""
	}
	name := u.DisplayName
	if name == "" {
		name = u.Name
	}
	return mirror.Actor("linear", name, b.Config.Users), u.Name
}

func (b *Bridge) rootItem(is Issue, channel string) mirror.Item {
	labels := map[string]string{"issue": is.Identifier, "state": is.State}
	if is.PriorityLabel != "" {
		labels["priority"] = mirror.Value(is.PriorityLabel)
	}
	if is.Project != "" {
		labels["project"] = mirror.Value(is.Project)
	}
	for _, l := range is.Labels {
		labels["tag."+mirror.Name(l)] = ""
	}
	if is.Assignee != nil {
		actor, _ := b.actor(is.Assignee)
		labels["assignee."+mirror.Name(actor)] = ""
	}
	text := fmt.Sprintf("%s: %s\n%s", is.Identifier, mirror.Value(is.Title), is.URL)
	if d := strings.TrimSpace(is.Description); d != "" {
		text += "\n\n" + mirror.Mentions(d, b.Config.Users)
	}
	author, name := b.actor(is.Creator)
	return mirror.Item{Key: is.ID, Channel: channel, Author: author, AuthorName: name, Text: text, Labels: labels, Managed: rootLabels}
}

func (b *Bridge) syncIssue(ctx context.Context, is Issue) error {
	channel, ok := b.Config.channel(is.Team, is.ProjectID)
	if !ok {
		return nil
	}
	m := b.mirror()
	if _, err := m.Upsert(ctx, b.rootItem(is, channel)); err != nil {
		return err
	}
	keep := map[string]bool{}
	var errs []error
	for _, c := range is.Comments {
		author, name := b.actor(c.User)
		it := mirror.Item{Key: is.ID + "/comment/" + c.ID, Parent: is.ID, Author: author, AuthorName: name, Text: mirror.Mentions(c.Body, b.Config.Users)}
		keep[it.Key] = true
		_, err := m.Upsert(ctx, it)
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return m.Prune(ctx, is.ID, keep)
}

func (b *Bridge) Outbound(ctx context.Context) error {
	m := b.mirror()
	return m.Changes(ctx, func(c bus.Change, msg bus.Message) error {
		if msg.DeletedAt != nil {
			return nil
		}
		switch c.Kind {
		case "post":
			if !mirror.Person(msg.Author) {
				return nil
			}
			if linked, err := m.Linked(ctx, msg.ID); err != nil || linked {
				return err
			}
			if msg.Re == 0 {
				return b.openIssue(ctx, msg)
			}
			return b.comment(ctx, msg)
		case "react":
			return b.reactions(ctx, msg)
		}
		return nil
	})
}

func (b *Bridge) openIssue(ctx context.Context, msg bus.Message) error {
	mapping, ok := b.Config.mapping(msg.Channel)
	if !ok {
		return nil
	}
	teamID, err := b.teamID(ctx, mapping.Team)
	if err != nil {
		return err
	}
	title, rest, _ := strings.Cut(strings.TrimSpace(msg.Text), "\n")
	title = mirror.Value(title)
	if r := []rune(title); len(r) > 200 {
		title = string(r[:200])
	}
	description := strings.TrimSpace(rest + "\n\nOpened from mission by " + msg.Author + ".")
	is, err := b.API.CreateIssue(ctx, NewIssue{TeamID: teamID, ProjectID: mapping.Project, Title: title, Description: description})
	if err != nil {
		return fmt.Errorf("linear issue from message %d: %w", msg.ID, err)
	}
	if err := b.Links.PutLink(ctx, bus.Link{System: System, Key: is.ID, Message: msg.ID, Origin: bus.LinkOriginBus}); err != nil {
		return err
	}
	_, err = b.mirror().Upsert(ctx, b.rootItem(is, msg.Channel))
	return err
}

func (b *Bridge) teamID(ctx context.Context, key string) (string, error) {
	if id, ok := b.teamIDs[key]; ok {
		return id, nil
	}
	id, err := b.API.TeamID(ctx, key)
	if err != nil {
		return "", err
	}
	if b.teamIDs == nil {
		b.teamIDs = map[string]string{}
	}
	b.teamIDs[key] = id
	return id, nil
}

func (b *Bridge) comment(ctx context.Context, msg bus.Message) error {
	root, ok, err := b.mirror().Root(ctx, msg)
	if err != nil || !ok {
		return err
	}
	if _, mapped := b.Config.mapping(msg.Channel); !mapped {
		return nil
	}
	c, err := b.API.CreateComment(ctx, root.Key, fmt.Sprintf("**%s** (mission): %s", msg.Author, msg.Text))
	if err != nil {
		return fmt.Errorf("linear comment from message %d: %w", msg.ID, err)
	}
	return b.Links.PutLink(ctx, bus.Link{System: System, Key: root.Key + "/comment/" + c.ID, Message: msg.ID, Origin: bus.LinkOriginBus})
}

func (b *Bridge) reactions(ctx context.Context, msg bus.Message) error {
	link, err := b.Links.LinkByMessage(ctx, System, msg.ID)
	if errors.Is(err, bus.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, commentID, ok := strings.Cut(link.Key, "/comment/")
	if !ok {
		return nil
	}
	for _, emoji := range []string{"thumbs_up", "heart", "eyes", "white_check_mark", "tada", "smile"} {
		cursor := "reaction:" + commentID + ":" + emoji
		have, err := b.Links.SyncCursor(ctx, System, cursor)
		if err != nil && !errors.Is(err, bus.ErrNotFound) {
			return err
		}
		want := slices.ContainsFunc(msg.Reactions[emoji], func(a string) bool { return a != Bot && !strings.HasPrefix(a, Bot+".") })
		switch {
		case want && have == "":
			id, err := b.API.CreateReaction(ctx, commentID, linearEmoji[emoji])
			if err != nil {
				return fmt.Errorf("linear reaction on %s: %w", commentID, err)
			}
			err = b.Links.SetSyncCursor(ctx, System, cursor, id)
			if err != nil {
				return err
			}
		case !want && have != "":
			if err := b.API.DeleteReaction(ctx, have); err != nil {
				return fmt.Errorf("linear reaction on %s: %w", commentID, err)
			}
			if err := b.Links.SetSyncCursor(ctx, System, cursor, ""); err != nil {
				return err
			}
		}
	}
	return nil
}
