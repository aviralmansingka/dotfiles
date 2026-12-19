package githubsync

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/mirror"
)

const (
	System = "github"
	Bot    = "github"
)

var (
	rootLabels = []string{"state", "review", "head", "tag.", "assignee."}
	ciLabels   = []string{"ci."}
)

type Bridge struct {
	Store  bus.Store
	Links  bus.Links
	API    API
	Config Config
	Now    func() time.Time
	Report func(error)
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
	for _, r := range b.Config.Repos {
		errs = append(errs, b.poll(ctx, r))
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

func (b *Bridge) poll(ctx context.Context, r Repo) error {
	cursor := "since:" + r.Repo
	since := b.now().Add(-b.Config.Backfill)
	raw, err := b.Links.SyncCursor(ctx, System, cursor)
	switch {
	case err == nil:
		if since, err = time.Parse(time.RFC3339Nano, raw); err != nil {
			return fmt.Errorf("github cursor %s: %w", cursor, err)
		}
	case !errors.Is(err, bus.ErrNotFound):
		return err
	}
	issues, err := b.API.Issues(ctx, r.Repo, since)
	if err != nil {
		return err
	}
	var errs []error
	latest := since
	for _, is := range issues {
		errs = append(errs, b.syncIssue(ctx, r, is))
		if is.UpdatedAt.After(latest) {
			latest = is.UpdatedAt
		}
	}
	pulls, err := b.API.OpenPulls(ctx, r.Repo)
	errs = append(errs, err)
	for _, p := range pulls {
		errs = append(errs, b.syncChecks(ctx, r, p.Number, p.Head.SHA))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return b.Links.SetSyncCursor(ctx, System, cursor, latest.UTC().Format(time.RFC3339Nano))
}

func rootKey(repo string, number int) string { return fmt.Sprintf("%s#%d", repo, number) }

func (b *Bridge) actor(login string) string { return mirror.Actor("github", login, b.Config.Users) }

func (b *Bridge) item(key, parent, login, text string) mirror.Item {
	return mirror.Item{Key: key, Parent: parent, Author: b.actor(login), AuthorName: login, Text: mirror.Mentions(text, b.Config.Users)}
}

func (b *Bridge) syncIssue(ctx context.Context, r Repo, is Issue) error {
	m := b.mirror()
	key := rootKey(r.Repo, is.Number)
	kind := "Issue"
	labels := map[string]string{"state": is.State}
	for _, l := range is.Labels {
		labels["tag."+mirror.Name(l.Name)] = ""
	}
	for _, a := range is.Assignees {
		labels["assignee."+mirror.Name(a.Login)] = ""
	}
	var reviews []Review
	var notes []ReviewComment
	if is.PullRequest != nil {
		kind = "PR"
		pull, err := b.API.Pull(ctx, r.Repo, is.Number)
		if err != nil {
			return err
		}
		if pull.Merged {
			labels["state"] = "merged"
		}
		labels["head"] = pull.Head.SHA
		if reviews, err = b.API.Reviews(ctx, r.Repo, is.Number); err != nil {
			return err
		}
		if s := reviewState(reviews); s != "" {
			labels["review"] = s
		}
		if notes, err = b.API.ReviewComments(ctx, r.Repo, is.Number); err != nil {
			return err
		}
	}
	comments, err := b.API.Comments(ctx, r.Repo, is.Number)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("%s #%d: %s\n%s", kind, is.Number, mirror.Value(is.Title), is.HTMLURL)
	if body := strings.TrimSpace(is.Body); body != "" {
		text += "\n\n" + body
	}
	root := b.item(key, "", is.User.Login, text)
	root.Channel, root.Labels, root.Managed = r.Channel, labels, rootLabels
	if _, err := m.Upsert(ctx, root); err != nil {
		return err
	}
	var items []mirror.Item
	for _, c := range comments {
		items = append(items, b.item(fmt.Sprintf("%s/comment/%d", key, c.ID), key, c.User.Login, c.Body))
	}
	for _, rv := range reviews {
		if t := reviewText(rv); t != "" {
			items = append(items, b.item(fmt.Sprintf("%s/review/%d", key, rv.ID), key, rv.User.Login, t))
		}
	}
	for _, n := range notes {
		items = append(items, b.item(fmt.Sprintf("%s/review-comment/%d", key, n.ID), key, n.User.Login, noteText(n)))
	}
	keep := map[string]bool{}
	var errs []error
	for _, it := range items {
		keep[it.Key] = true
		_, err := m.Upsert(ctx, it)
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return m.Prune(ctx, key, keep)
}

func reviewState(reviews []Review) string {
	latest := map[string]string{}
	for _, rv := range reviews {
		switch rv.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			latest[rv.User.Login] = rv.State
		}
	}
	state := ""
	for _, s := range latest {
		switch {
		case s == "CHANGES_REQUESTED":
			return "changes_requested"
		case s == "APPROVED":
			state = "approved"
		}
	}
	return state
}

func reviewText(rv Review) string {
	body := strings.TrimSpace(rv.Body)
	verb := map[string]string{"APPROVED": "approved", "CHANGES_REQUESTED": "requested changes"}[rv.State]
	switch {
	case verb == "":
		return body
	case body == "":
		return verb
	}
	return verb + ": " + body
}

func noteText(n ReviewComment) string {
	line := n.Line
	if line == 0 {
		line = n.OriginalLine
	}
	where := n.Path
	if line > 0 {
		where += ":" + strconv.Itoa(line)
	}
	return "`" + where + "` " + n.Body
}

func (b *Bridge) syncChecks(ctx context.Context, r Repo, number int, sha string) error {
	m := b.mirror()
	key := rootKey(r.Repo, number)
	link, err := b.Links.LinkByKey(ctx, System, key)
	if errors.Is(err, bus.ErrNotFound) || sha == "" {
		return nil
	}
	if err != nil {
		return err
	}
	runs, err := b.API.CheckRuns(ctx, r.Repo, sha)
	if err != nil {
		return err
	}
	root, err := m.Message(ctx, link.Message)
	if err != nil || root.DeletedAt != nil {
		return err
	}
	labels := map[string]string{}
	for _, run := range runs {
		name := "ci." + mirror.Name(run.Name)
		state := run.Conclusion
		if run.Status != "completed" || state == "" {
			state = "pending"
		}
		labels[name] = state
		if state != "failure" || root.Labels[name] == "failure" {
			continue
		}
		text := fmt.Sprintf("CI failed: %s on %s\n%s", run.Name, sha[:min(7, len(sha))], run.HTMLURL)
		if _, err := b.Store.Post(ctx, bus.PostInput{Channel: root.Channel, Re: root.ID, Author: Bot, Text: text,
			IdempotencyKey: fmt.Sprintf("github:%s/check/%d", key, run.ID)}); err != nil {
			return fmt.Errorf("github %s: CI reply: %w", key, err)
		}
	}
	_, err = m.Upsert(ctx, mirror.Item{Key: key, Labels: labels, Managed: ciLabels})
	return err
}

func (b *Bridge) outbound(channel, repo string) bool {
	for _, r := range b.Config.Repos {
		if r.Repo == repo && r.Channel == channel {
			return r.Outbound
		}
	}
	return false
}

func (b *Bridge) Outbound(ctx context.Context) error {
	m := b.mirror()
	return m.Changes(ctx, func(c bus.Change, msg bus.Message) error {
		if c.Kind != "post" || msg.DeletedAt != nil || !mirror.Person(msg.Author) {
			return nil
		}
		root, ok, err := m.Root(ctx, msg)
		if err != nil || !ok {
			return err
		}
		repo, num, _ := strings.Cut(root.Key, "#")
		number, err := strconv.Atoi(num)
		if err != nil || !b.outbound(msg.Channel, repo) {
			return nil
		}
		if linked, err := m.Linked(ctx, msg.ID); err != nil || linked {
			return err
		}
		comment, err := b.API.CreateComment(ctx, repo, number, fmt.Sprintf("**%s** (mission): %s", msg.Author, msg.Text))
		if err != nil {
			return fmt.Errorf("github comment on %s from message %d: %w", root.Key, msg.ID, err)
		}
		return b.Links.PutLink(ctx, bus.Link{System: System, Key: fmt.Sprintf("%s/comment/%d", root.Key, comment.ID), Message: msg.ID, Origin: bus.LinkOriginBus})
	})
}
