package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/bus"
)

const tailBatch = 500

const defaultWaitTimeout = 30 * time.Minute

func filterArgs(a platform.Args) string {
	var out string
	if target := a.At(1); target != "" {
		out += " " + shellQuote(target)
	}
	for _, flag := range []string{"re", "by", "label", "text"} {
		for _, v := range a.Flags[flag] {
			out += " --" + flag + " " + shellQuote(v)
		}
	}
	return out
}

func positiveInt(a platform.Args, flag string) (int, error) {
	n, err := strconv.Atoi(a.Get(flag))
	if err != nil || n <= 0 {
		return 0, mission.Problem("usage", "--%s requires a positive integer", flag)
	}
	return n, nil
}

func positiveDuration(a platform.Args, flag string) (time.Duration, error) {
	d, err := time.ParseDuration(a.Get(flag))
	if err != nil || d <= 0 {
		return 0, mission.Problem("usage", "--%s requires a positive duration such as 30s or 10m, got %q", flag, a.Get(flag))
	}
	return d, nil
}

func runTail(ctx context.Context, s bus.Store, a platform.Args, w io.Writer) error {
	f, err := cliReadFilter(a)
	if err != nil {
		return err
	}
	_, hasAfter := a.Flags["after"]
	_, hasLast := a.Flags["last"]
	if hasAfter && hasLast {
		return mission.Problem("usage", "use either --after or --last, not both")
	}
	print := func(m bus.Message) error {
		if a.Has("json") {
			b, err := json.Marshal(m)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(w, "%s\n", b)
			return err
		}
		_, err := io.WriteString(w, messageLine(m))
		return err
	}
	cursor := f.After
	if !hasAfter {
		head, err := s.Head(ctx)
		if err != nil {
			return err
		}
		if hasLast {
			n, err := positiveInt(a, "last")
			if err != nil {
				return err
			}
			last := f
			last.Before, last.Limit = head+1, n
			messages, err := s.Read(ctx, last)
			if err != nil {
				return err
			}
			for _, m := range messages {
				if err := print(m); err != nil {
					return err
				}
			}
		}
		cursor = head
	}
	for {
		head, err := s.Head(ctx)
		if err != nil {
			return tailEnd(ctx, err)
		}
		f.After, f.Limit = cursor, tailBatch
		messages, err := s.Read(ctx, f)
		if err != nil {
			return tailEnd(ctx, err)
		}
		for _, m := range messages {
			if err := print(m); err != nil {
				return err
			}
			cursor = m.ID
		}
		if len(messages) == tailBatch {
			continue
		}
		cursor = max(cursor, head)
		if _, err := bus.WaitSending(ctx, s, cursor, s.Wait); err != nil {
			return tailEnd(ctx, err)
		}
	}
}

func tailEnd(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func messageLine(m bus.Message) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#%d %s", m.ID, m.Channel)
	if m.Re != 0 {
		fmt.Fprintf(&b, " re #%d", m.Re)
	}
	fmt.Fprintf(&b, " %s %s", m.CreatedAt.Local().Format("15:04:05"), m.Author)
	if len(m.Labels) > 0 {
		keys := make([]string, 0, len(m.Labels))
		for k := range m.Labels {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			if m.Labels[k] != "" {
				keys[i] = k + "=" + m.Labels[k]
			}
		}
		fmt.Fprintf(&b, " [%s]", strings.Join(keys, " "))
	}
	b.WriteString(": ")
	b.WriteString(strings.ReplaceAll(strings.TrimRight(m.Text, "\n"), "\n", "\n    "))
	b.WriteString("\n")
	return b.String()
}

func runWait(ctx context.Context, s bus.Store, a platform.Args, base string, out busResponse) error {
	f, err := cliReadFilter(a)
	if err != nil {
		return err
	}
	timeout := defaultWaitTimeout
	if _, has := a.Flags["timeout"]; has {
		if timeout, err = positiveDuration(a, "timeout"); err != nil {
			return err
		}
	}
	cursor := f.After
	if _, has := a.Flags["after"]; !has {
		if cursor, err = s.Head(ctx); err != nil {
			return err
		}
	}
	next := func(after int64) string {
		n := base + " wait" + filterArgs(a) + " --after " + strconv.FormatInt(after, 10)
		if _, has := a.Flags["timeout"]; has {
			n += " --timeout " + shellQuote(a.Get("timeout"))
		}
		return n
	}
	out["next"] = next(cursor)
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		head, err := s.Head(waitCtx)
		if err == nil {
			f.After, f.Limit = cursor, 1
			var messages []bus.Message
			if messages, err = s.Read(waitCtx, f); err == nil && len(messages) > 0 {
				out["message"], out["next"] = messages[0], next(messages[0].ID)
				return nil
			}
		}
		if err == nil {
			cursor = max(cursor, head)
			out["next"] = next(cursor)
			_, err = bus.WaitSending(waitCtx, s, cursor, s.Wait)
		}
		if err != nil {
			return waitError(ctx, waitCtx, err, "no matching message within "+timeout.String())
		}
	}
}

func waitError(parent, waitCtx context.Context, err error, timedOut string) error {
	switch {
	case parent.Err() != nil:
		return mission.Problem("interrupted", "interrupted while waiting")
	case errors.Is(waitCtx.Err(), context.DeadlineExceeded):
		return mission.Problem("timeout", "%s", timedOut)
	}
	return err
}

func runInbox(ctx context.Context, s bus.Store, a platform.Args, actor, base string, out busResponse) error {
	out["next"] = base + " inbox --unread"
	if a.At(0) == "tags" && len(a.Pos) != 1 {
		return mission.Problem("usage", "tags takes no arguments")
	}
	switch a.At(1) {
	case "mark":
		return inboxMark(ctx, s, a, actor, base, out)
	case "follow", "unfollow":
		if len(a.Pos) != 3 {
			return mission.Problem("usage", "inbox %s CHANNEL|ID", a.At(1))
		}
		t, err := followTarget(a.At(2))
		if err != nil {
			return err
		}
		if a.At(1) == "follow" {
			err = s.Follow(ctx, actor, t)
		} else {
			err = s.Unfollow(ctx, actor, t)
		}
		if err != nil {
			return err
		}
		out["target"], out["next"] = t, base+" inbox follows"
		return nil
	case "snooze", "done":
		return inboxTriage(ctx, s, a, actor, base, out)
	case "follows":
		if len(a.Pos) != 2 {
			return mission.Problem("usage", "inbox follows takes no arguments")
		}
		follows, err := s.Follows(ctx, actor)
		if err == nil {
			out["follows"] = jsonList(follows)
		}
		return err
	case "":
	default:
		return mission.Problem("usage", "unknown inbox command %q; use mark, snooze, done, follow, unfollow, or follows", a.At(1))
	}
	q := bus.InboxQuery{Actor: actor, UnreadOnly: a.Has("unread") || a.At(0) == "tags", Tags: a.At(0) == "tags", Reason: a.Get("reason"),
		Snoozed: a.Has("snoozed"), Done: a.Has("done")}
	if q.Snoozed && q.Done {
		return mission.Problem("usage", "use --snoozed or --done, not both")
	}
	if _, has := a.Flags["reason"]; has {
		if err := bus.ValidReason(q.Reason); err != nil {
			return err
		}
	}
	if _, has := a.Flags["after"]; has && a.Get("after") != "0" {
		id, err := positiveID(a.Get("after"), "--after")
		if err != nil {
			return err
		}
		q.After = id
	}
	if _, has := a.Flags["limit"]; has {
		n, err := positiveInt(a, "limit")
		if err != nil {
			return err
		}
		q.Limit = n
	}
	var wait time.Duration
	if _, has := a.Flags["wait"]; has {
		var err error
		if wait, err = positiveDuration(a, "wait"); err != nil {
			return err
		}
	}
	next := func(after int64) string {
		n := base + " " + a.At(0)
		if q.UnreadOnly && !q.Tags {
			n += " --unread"
		}
		for _, flag := range []string{"snoozed", "done"} {
			if a.Has(flag) {
				n += " --" + flag
			}
		}
		for _, flag := range []string{"reason", "wait", "limit"} {
			if _, has := a.Flags[flag]; has {
				n += " --" + flag + " " + shellQuote(a.Get(flag))
			}
		}
		if after > 0 {
			n += " --after " + strconv.FormatInt(after, 10)
		}
		return n
	}
	out["next"] = next(q.After)
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		head, err := s.Head(ctx)
		if err != nil {
			return err
		}
		entries, err := s.Inbox(ctx, q)
		if err != nil {
			return err
		}
		if len(entries) > 0 || wait == 0 {
			out["entries"] = jsonList(entries)
			if len(entries) > 0 {
				out["next"] = next(entries[len(entries)-1].Message.ID)
			}
			return nil
		}
		if _, err := bus.WaitSending(waitCtx, s, head, s.Wait); err != nil {
			if ctx.Err() == nil && errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
				out["entries"], out["timed_out"] = []bus.InboxEntry{}, true
				return nil
			}
			return waitError(ctx, waitCtx, err, "")
		}
	}
}

func followTarget(arg string) (bus.FollowTarget, error) {
	if decimal(arg) {
		id, err := positiveID(arg, "thread id")
		return bus.FollowTarget{Thread: id}, err
	}
	return bus.FollowTarget{Channel: arg}, bus.ValidChannel(arg)
}

func inboxTriage(ctx context.Context, s bus.Store, a platform.Args, actor, base string, out busResponse) error {
	usage := "inbox snooze ID... (--until T | --for D | --off) | inbox done ID... [--undo]"
	if len(a.Pos) < 3 {
		return mission.Problem("usage", "%s", usage)
	}
	var ids []int64
	for _, arg := range a.Pos[2:] {
		id, err := positiveID(arg, "message id")
		if err != nil {
			return err
		}
		ids = append(ids, id)
	}
	var n int
	var err error
	if a.At(1) == "done" {
		n, err = s.Done(ctx, actor, ids, !a.Has("undo"))
	} else {
		var until time.Time
		_, hasUntil := a.Flags["until"]
		_, hasFor := a.Flags["for"]
		switch {
		case btoi(hasUntil)+btoi(hasFor)+btoi(a.Has("off")) != 1:
			return mission.Problem("usage", "%s", usage)
		case hasUntil:
			until, err = scheduleTime(a, "until", platform.Now())
		case hasFor:
			var d time.Duration
			d, err = positiveDuration(a, "for")
			until = platform.Now().Add(d)
		}
		if err != nil {
			return err
		}
		if n, err = s.Snooze(ctx, actor, ids, until); err == nil && !until.IsZero() {
			out["until"] = until.UTC()
		}
	}
	if err == nil {
		out["changed"], out["next"] = n, base+" inbox --snoozed"
		if a.At(1) == "done" {
			out["next"] = base + " inbox --done"
		}
	}
	return err
}

func inboxMark(ctx context.Context, s bus.Store, a platform.Args, actor, base string, out busResponse) error {
	_, through := a.Flags["through"]
	var n int
	var err error
	switch {
	case through && (len(a.Pos) != 2 || a.Has("unread")):
		return mission.Problem("usage", "inbox mark --through ID takes no other id and no --unread")
	case through:
		var id int64
		if id, err = positiveID(a.Get("through"), "--through"); err != nil {
			return err
		}
		n, err = s.MarkReadThrough(ctx, actor, id)
	case len(a.Pos) != 3:
		return mission.Problem("usage", "inbox mark ID [--unread] | inbox mark --through ID")
	default:
		var id int64
		if id, err = positiveID(a.At(2), "message id"); err != nil {
			return err
		}
		if a.Has("unread") {
			n, err = s.MarkUnread(ctx, actor, []int64{id})
		} else {
			n, err = s.MarkRead(ctx, actor, []int64{id})
		}
	}
	if err == nil {
		out["changed"], out["next"] = n, base+" inbox --unread"
	}
	return err
}

func runWatch(ctx context.Context, s bus.Store, a platform.Args, actor, base string, out busResponse) error {
	out["next"] = base + " watch"
	if a.At(0) == "watch" && len(a.Pos) == 1 {
		watches, err := s.Watches(ctx, actor)
		out["watches"] = jsonList(watches)
		return err
	}
	if len(a.Pos) != 2 {
		return mission.Problem("usage", "watch [CHANNEL|ID] | unwatch CHANNEL|ID")
	}
	t, err := followTarget(a.At(1))
	if err != nil {
		return err
	}
	if a.At(0) == "watch" {
		err = s.Follow(ctx, actor, t)
	} else {
		err = s.Unfollow(ctx, actor, t)
	}
	out["target"] = t
	return err
}

func runSearch(ctx context.Context, s bus.Store, a platform.Args, base string, out busResponse) error {
	out["next"] = base + " channels"
	words := strings.Join(a.Pos[1:], " ")
	for _, flag := range []string{"channel", "from", "before", "after", "has"} {
		for _, v := range a.Flags[flag] {
			prefix := flag + ":"
			if flag == "channel" {
				prefix = "in:"
			}
			words += " " + prefix + v
		}
	}
	for _, has := range []string{"has:file", "has:link"} {
		if a.Has(has) {
			words += " " + has
		}
	}
	q, err := bus.ParseSearch(words, platform.Now())
	if err != nil {
		return mission.Problem("usage", "search QUERY [--channel C] [--from ACTOR] [--before T] [--after T] [--has file|link]: %v", err)
	}
	if _, has := a.Flags["limit"]; has {
		if q.Limit, err = positiveInt(a, "limit"); err != nil {
			return err
		}
	}
	hits, err := s.Search(ctx, q)
	if err != nil {
		return err
	}
	out["hits"] = jsonList(hits)
	if len(hits) > 0 {
		out["next"] = base + " read " + strconv.FormatInt(threadOf(hits[0].Message), 10)
	}
	return nil
}

func threadOf(m bus.Message) int64 {
	if m.Re != 0 {
		return m.Re
	}
	return m.ID
}
