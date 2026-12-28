package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/adapters/unfurl"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const busHelp = `Message bus (uses $MISSION_BUS or ~/.local/state/mission/bus.db, not the vault):
  mission whoami | actors | actors register
      actors register adds you to the actors list, so others can @mention you
      before your first post.
  mission presence [--ttl 30s] | presence --off
      Hold (or drop) a live-session lease for TTL; mission dispatch leaves
      mentions of a live actor to its running session.
  mission channels [prefix] | channels create PATH [--private] | channels archive|restore PATH
  mission post CHANNEL|ID TEXT [--file F] [--attach PATH]... [--label k=v]... [--evidence PATH]...
      [--idempotency-key K]
      A post may set mission.reason=failure, decision or checkpoint with
      --label; the people it mentions then get it in their inbox as that
      reason.
  mission reply ID TEXT [same options as post]
  mission attachment get ID|SHA256 [--output PATH]
      Print an attachment and the path of its stored bytes, or copy them to PATH.
  mission unfurl URL [--fresh]
      Print the link preview card holotable shows for URL, from the bus cache
      unless --fresh. GITHUB_TOKEN and LINEAR_API_KEY are used when set.
  mission edit ID TEXT|--file F [--if-revision N]
      Replace the text of your own message; --if-revision refuses a stale edit.
  mission delete ID
      Delete your own message; its replies stay.
  mission react ID EMOJI [--remove]
      Add (or remove) your reaction: eyes, :eyes: or 👀. Reactions skip the inbox.
  mission typing CHANNEL [--thread ID]
      Show "you are typing" in CHANNEL (or its thread ID) for about 5 s; repeat
      it every few seconds while writing. Posting there clears it.
  mission label ID LABEL [--off]
      Add (or remove) a label on any message: decision, blocked, done or k=v.
  mission read [CHANNEL|CHANNEL/|ID] [--re ID] [--by ACTOR] [--label k[=v]]...
      [--text S] [--after ID] [--before ID] [--limit N] [--last N] [--mark]
      --last N reads the newest N matches; it excludes --after, --before, --limit.
  mission tail [CHANNEL|CHANNEL/|ID] [--re ID] [--by ACTOR] [--label k[=v]]...
      [--text S] [--after ID | --last N] [--json]
      Stream matching messages until interrupted: one text line each, or one
      JSON message per line with --json. Starts at the newest message.
  mission wait [CHANNEL|CHANNEL/|ID] [--re ID] [--by ACTOR] [--label k[=v]]...
      [--text S] [--after ID] [--timeout 30m]
      Block until a matching message exists after the cursor (default: now) and
      print it; data.next waits for the one after it. Exits 1 on timeout.
  mission tags [--reason mention|thread] [--after ID] [--limit N] [--wait D]
      Read unread posts in followed threads, including tagged roots;
      --reason mention keeps only your mentions.
  mission inbox [--unread] [--reason mention|thread|channel|decision|failure|checkpoint] [--wait D]
      [--after ID] [--limit N] [--snoozed | --done]
      --wait blocks up to D while the result is empty; --snoozed and --done
      list the entries you put away instead.
  mission inbox mark ID [--unread] | inbox mark --through ID
  mission inbox snooze ID... (--until T | --for D | --off)
      Hide entries until T (17:00, tomorrow 9:00, RFC 3339) or for D; each
      comes back unread when due. --off brings them back now.
  mission inbox done ID... [--undo]
      Mark entries done: read and removed from the inbox; --undo restores them.
  mission inbox follow|unfollow CHANNEL|ID | inbox follows
  mission watch [CHANNEL|ID] | unwatch CHANNEL|ID
      Watch a channel or a thread: its posts by people land in your inbox
      (an agent's mention or dispatch wake too); with no target, list your
      watches. Posting in a thread follows it without watching it.
  mission search QUERY [--channel C] [--from ACTOR] [--before T] [--after T]
      [--has file|link] [--limit N]
      Full-text search, newest first; words match as prefixes, accents
      ignored. QUERY may carry the same filters as in:#C from:@A has:file
      has:link before:T after:T. T is 2026-01-02, today, yesterday or an age
      such as 3d or 12h; --channel includes its descendants. Each hit has the
      message and a snippet with the matches in «».
  mission schedule CHANNEL|ID TEXT (--in D | --at T | --every R)
      [--until T | --for D | --times N] [--label k=v]...
      Post TEXT later as you: once after --in or at --at, or every --every
      (first send one interval out unless --in or --at). R is a duration
      (2h, 3d, 1w) or hour, day, week or weekday, which skips Saturday and
      Sunday: --every weekday --at 9:00 is a standup. --for runs from the
      first send. T is RFC 3339 or local 2006-01-02T15:04. Scheduled posts
      carry mission.schedule=sN and land in your own inbox too.
  mission schedule cancel sN
  mission schedules [--all] | schedules run
      Lists your pending schedules; --all adds everyone's, finished included.
      tail, wait, inbox --wait, tags --wait and holotable send due schedules
      once a second; schedules run sends them once (for a systemd timer).

  --as PROFILE overrides $MISSION_ACTOR; identity is $USER/PROFILE or $USER.
  A trailing slash reads a channel and its descendants. An ID reads its thread.
  --mark advances your read position in each channel through the messages shown,
  stopping before any message of that channel the read did not show.
  Private channels are hidden from listings, not protected from reads or posts.
  --file supplies text (or appends it after TEXT); use a regular file up to 1 MiB.
  --attach adds a file to the message (up to 10, 25 MiB each); --file does not.
  @profile mentions $USER/profile. Wrap literal @tokens in backticks.
  Mentions land in the inbox as mention; replies in a thread you posted in or
  follow as thread; posts in a channel you follow as channel (strongest wins).
  Agents ($USER/PROFILE) get thread and channel entries only for posts by
  people; another agent must @mention them. Tagging an actor follows the thread for it. The human inbox shows only
  decision, failure and checkpoint; ordinary messages stay unread in Tags.
  Bus commands return JSON (tail streams lines). data.next continues the read.
`

type busResponse map[string]any

func isBusCommand(verb string) bool {
	switch verb {
	case "whoami", "actors", "presence", "channels", "post", "reply", "edit", "delete", "react", "typing", "label", "read", "tail", "wait", "inbox", "tags", "watch", "unwatch", "search", "attachment", "unfurl", "schedule", "schedules":
		return true
	}
	return false
}

// busProfile is the profile from --as, else $MISSION_ACTOR. An explicit empty
// --as selects the bare $USER identity.
func busProfile(a Args) string {
	if _, explicit := a.Flags["as"]; explicit {
		return a.Get("as")
	}
	return os.Getenv("MISSION_ACTOR")
}

func cmdBus(a Args, parseErr error) int {
	profile := busProfile(a)
	base := "mission"
	if profile != "" || len(a.Flags["as"]) != 0 {
		base += " --as " + ledger.ShellQuote(profile)
	}
	out := busResponse{"next": base + " read"}
	if parseErr != nil {
		return emit(out, parseErr)
	}
	if a.Has("help") {
		out["usage"] = busHelp
		return emit(out, nil)
	}
	a.Pos = append(a.Pos, a.Command...)
	actor, err := ledger.Actor(profile)
	if err != nil {
		return emit(out, err)
	}
	for k := range a.Flags {
		if !busOptionAllowed(a.At(0), a.At(1), k) {
			return emit(out, mission.Problem("usage", "%s does not take --%s", busSubcommand(a.At(0), a.At(1)), k))
		}
	}
	if a.At(0) == "whoami" {
		if len(a.Pos) != 1 {
			return emit(out, mission.Problem("usage", "whoami takes no arguments"))
		}
		out["actor"] = actor
		return emit(out, nil)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s, err := openBus(ctx)
	if err != nil {
		return emit(out, ledger.BusError(err))
	}
	defer s.Close()
	if a.At(0) == "tail" {
		if err := runTail(ctx, s, a, os.Stdout); err != nil {
			return emit(out, ledger.BusError(err))
		}
		return 0
	}
	if a.At(0) == "attachment" {
		return emit(out, ledger.BusError(runAttachment(ctx, s, a, out)))
	}
	if a.At(0) == "unfurl" {
		return emit(out, ledger.BusError(runUnfurl(ctx, s, a, out)))
	}
	return emit(out, ledger.BusError(runBus(ctx, s, a, actor, base, out)))
}

var busSubOptions = map[string][]string{
	"channels":         {},
	"actors register":  {},
	"channels create":  {"private"},
	"channels archive": {},
	"channels restore": {},
	"inbox":            {"unread", "reason", "wait", "after", "limit", "snoozed", "done"},
	"tags":             {"unread", "reason", "wait", "after", "limit"},
	"inbox mark":       {"through", "unread"},
	"inbox snooze":     {"until", "for", "off"},
	"inbox done":       {"undo"},
	"inbox follow":     {},
	"inbox unfollow":   {},
	"inbox follows":    {},
	"attachment get":   {"output"},
	"unfurl":           {"fresh"},
	"schedule cancel":  {},
	"schedules run":    {},
}

func busSubcommand(verb, sub string) string {
	switch {
	case verb == "channels" && (sub == "create" || sub == "archive" || sub == "restore"), verb == "attachment" && sub == "get", verb == "actors" && sub == "register",
		verb == "inbox" && (sub == "mark" || sub == "snooze" || sub == "done" || sub == "follow" || sub == "unfollow" || sub == "follows"),
		verb == "schedule" && sub == "cancel", verb == "schedules" && sub == "run":
		return verb + " " + sub
	}
	return verb
}

func busOptionAllowed(verb, sub, key string) bool {
	switch key {
	case "as", "json", "help":
		return true
	}
	if allowed, ok := busSubOptions[busSubcommand(verb, sub)]; ok {
		return slices.Contains(allowed, key)
	}
	value, isSwitch := busOption(verb, key)
	return value || isSwitch
}

func runBus(ctx context.Context, s bus.Store, a Args, actor, base string, out busResponse) error {
	switch a.At(0) {
	case "actors":
		if a.At(1) == "register" && len(a.Pos) == 2 {
			out["actor"], out["next"] = actor, base+" actors"
			return s.RegisterActor(ctx, actor, "")
		}
		if len(a.Pos) != 1 {
			return mission.Problem("usage", "actors takes no arguments; use actors register to add yourself")
		}
		actors, err := s.Actors(ctx)
		if err == nil {
			out["actors"] = jsonList(actors)
		}
		return err
	case "channels":
		if a.At(1) == "create" {
			if len(a.Pos) != 3 {
				return mission.Problem("usage", "channels create PATH [--private]")
			}
			path := a.At(2)
			if err := s.CreateChannel(ctx, path, a.Has("private"), actor); err != nil {
				return err
			}
			out["channel"], out["next"] = path, base+" read "+ledger.ShellQuote(path)
			return nil
		}
		if a.At(1) == "archive" || a.At(1) == "restore" {
			if len(a.Pos) != 3 {
				return mission.Problem("usage", "channels %s PATH", a.At(1))
			}
			archiver, ok := s.(bus.Archiver)
			if !ok {
				return mission.Problem("unsupported", "this bus cannot archive channels")
			}
			path := a.At(2)
			if err := archiver.ArchiveChannel(ctx, actor, path, a.At(1) == "archive"); err != nil {
				return err
			}
			out["channel"], out["archived"], out["next"] = path, a.At(1) == "archive", base+" channels"
			return nil
		}
		if len(a.Pos) > 2 {
			return mission.Problem("usage", "channels [prefix] | channels create PATH [--private] | channels archive|restore PATH")
		}
		prefix := strings.TrimSuffix(a.At(1), "/")
		if a.At(1) != "" {
			if err := bus.ValidChannel(prefix); err != nil {
				return err
			}
		}
		channels, err := s.Channels(ctx, bus.ChannelFilter{Prefix: prefix, Actor: actor})
		if err == nil {
			out["channels"] = jsonList(channels)
			if prefix != "" {
				out["next"] = base + " read " + ledger.ShellQuote(prefix+"/")
			}
		}
		return err
	case "post", "reply":
		p, err := cliPost(ctx, s, a, actor)
		if err != nil {
			if key := p.Message.IdempotencyKey; key != "" {
				out["idempotency_key"] = key
			}
			return err
		}
		target := ledger.ShellQuote(p.Message.Channel)
		if p.Message.Re != 0 {
			target = strconv.FormatInt(p.Message.Re, 10)
		}
		out["message"], out["duplicate"] = p.Message, p.Duplicate
		out["next"] = base + " read " + target + " --after " + strconv.FormatInt(p.Message.ID, 10)
		return nil
	case "edit", "delete", "react", "label":
		m, err := cliChange(ctx, s, a, actor)
		if err != nil {
			return err
		}
		out["message"] = m
		out["next"] = base + " read " + strconv.FormatInt(m.ID, 10)
		return nil
	case "typing":
		return cliTyping(ctx, s, a, actor, base, out)
	case "presence":
		return cliPresence(ctx, s, a, actor, base, out)
	case "read":
		f, err := cliReadFilter(a)
		if err != nil {
			return err
		}
		out["next"] = readNext(base, a, f)
		_, last := a.Flags["last"]
		if last {
			for _, k := range []string{"after", "before", "limit"} {
				if _, has := a.Flags[k]; has {
					return mission.Problem("usage", "use --last without --after, --before, or --limit")
				}
			}
			n, err := positiveInt(a, "last")
			if err != nil {
				return err
			}
			head, err := s.Head(ctx)
			if err != nil {
				return err
			}
			f.Before, f.Limit = head+1, n
		}
		messages, err := s.Read(ctx, f)
		if err != nil {
			return err
		}
		if a.Has("mark") {
			if err := markShown(ctx, s, actor, messages); err != nil {
				return err
			}
		}
		switch {
		case last:
			f.Before, f.Limit, f.After = 0, 0, f.Before-1
		case len(messages) > 0 && f.Before > 0 && f.After == 0:
			f.Before = messages[0].ID
		case len(messages) > 0:
			f.After = messages[len(messages)-1].ID
		}
		out["messages"], out["next"] = jsonList(messages), readNext(base, a, f)
		return nil
	case "wait":
		return runWait(ctx, s, a, base, out)
	case "inbox", "tags":
		return runInbox(ctx, s, a, actor, base, out)
	case "watch", "unwatch":
		return runWatch(ctx, s, a, actor, base, out)
	case "search":
		return runSearch(ctx, s, a, base, out)
	case "schedule", "schedules":
		return runSchedule(ctx, s, a, actor, base, out)
	}
	return mission.Problem("usage", "unknown bus command %q", a.At(0))
}

func markShown(ctx context.Context, s bus.Store, actor string, shown []bus.Message) error {
	positions, err := s.ReadPositions(ctx, actor)
	if err != nil {
		return err
	}
	pos := map[string]int64{}
	for _, p := range positions {
		pos[p.Channel] = p.LastReadID
	}
	seen := map[int64]bool{}
	latest := map[string]int64{}
	var channels []string
	for _, m := range shown {
		seen[m.ID] = true
		if _, ok := latest[m.Channel]; !ok {
			channels = append(channels, m.Channel)
		}
		latest[m.Channel] = max(latest[m.Channel], m.ID)
	}
	for _, channel := range channels {
		from := pos[channel]
		if latest[channel] <= from {
			continue
		}
		pending, err := s.Read(ctx, bus.ReadFilter{Channel: channel, After: from, Before: latest[channel] + 1})
		if err != nil {
			return err
		}
		through := from
		for _, m := range pending {
			if !seen[m.ID] {
				break
			}
			through = m.ID
		}
		if through > from {
			if err := s.SetReadPosition(ctx, actor, channel, through); err != nil {
				return err
			}
		}
	}
	return nil
}

func cliChange(ctx context.Context, s bus.Store, a Args, actor string) (bus.Message, error) {
	if a.At(0) == "react" {
		if len(a.Pos) != 3 {
			return bus.Message{}, mission.Problem("usage", "react ID EMOJI [--remove]")
		}
		id, err := positiveID(a.At(1), "react")
		if err != nil {
			return bus.Message{}, err
		}
		return s.React(ctx, actor, id, a.At(2), a.Has("remove"))
	}
	if a.At(0) == "label" {
		if len(a.Pos) != 3 {
			return bus.Message{}, mission.Problem("usage", "label ID LABEL [--off]")
		}
		id, err := positiveID(a.At(1), "label")
		if err != nil {
			return bus.Message{}, err
		}
		return s.Label(ctx, actor, id, a.At(2), !a.Has("off"))
	}
	if a.At(0) == "delete" {
		if len(a.Pos) != 2 {
			return bus.Message{}, mission.Problem("usage", "delete ID")
		}
		id, err := positiveID(a.At(1), "delete")
		if err != nil {
			return bus.Message{}, err
		}
		return s.Delete(ctx, actor, id)
	}
	_, hasFile := a.Flags["file"]
	if len(a.Pos) > 3 || len(a.Pos) < 2 || (len(a.Pos) < 3 && !hasFile) {
		return bus.Message{}, mission.Problem("usage", "edit ID TEXT (or --file F) [--if-revision N]")
	}
	id, err := positiveID(a.At(1), "edit")
	if err != nil {
		return bus.Message{}, err
	}
	text := a.At(2)
	if hasFile {
		body, err := ledger.BoundedFile(a.Get("file"), 1<<20)
		if err != nil {
			return bus.Message{}, err
		}
		if text != "" {
			text += "\n"
		}
		text += string(body)
	}
	revision := bus.AnyRevision
	if _, set := a.Flags["if-revision"]; set {
		revision, err = strconv.ParseInt(a.Get("if-revision"), 10, 64)
		if err != nil || revision < 0 {
			return bus.Message{}, mission.Problem("usage", "--if-revision requires a revision number, got %q", a.Get("if-revision"))
		}
	}
	return s.Edit(ctx, actor, id, text, revision)
}

func cliPresence(ctx context.Context, s bus.Store, a Args, actor, base string, out busResponse) error {
	if len(a.Pos) != 1 {
		return mission.Problem("usage", "presence [--ttl 30s] | presence --off")
	}
	ttl := 30 * time.Second
	if a.Has("off") {
		ttl = 0
	} else if _, set := a.Flags["ttl"]; set {
		var err error
		if ttl, err = positiveDuration(a, "ttl"); err != nil {
			return err
		}
	}
	p, ok := s.(interface {
		SetPresence(context.Context, string, time.Duration) error
	})
	if !ok {
		return mission.Problem("usage", "this bus store has no presence")
	}
	if err := p.SetPresence(ctx, actor, ttl); err != nil {
		return err
	}
	out["actor"], out["live"], out["next"] = actor, ttl > 0, base+" actors"
	if ttl > 0 {
		out["live_until"] = time.Now().Add(ttl).UTC()
	}
	return nil
}

func cliTyping(ctx context.Context, s bus.Store, a Args, actor, base string, out busResponse) error {
	if len(a.Pos) != 2 {
		return mission.Problem("usage", "typing CHANNEL [--thread ID]")
	}
	channel := a.At(1)
	var thread int64
	if _, set := a.Flags["thread"]; set {
		id, err := positiveID(a.Get("thread"), "typing --thread")
		if err != nil {
			return err
		}
		thread = id
	}
	if err := s.Typing(ctx, actor, channel, thread); err != nil {
		return err
	}
	typers, err := s.Typers(ctx)
	if err != nil {
		return err
	}
	here := []bus.Typer{}
	for _, t := range typers {
		if t.Channel == channel && t.Thread == thread {
			here = append(here, t)
		}
	}
	out["typers"] = here
	target := ledger.ShellQuote(channel)
	if thread != 0 {
		target = strconv.FormatInt(thread, 10)
	}
	out["next"] = base + " read " + target
	return nil
}

func cliPost(ctx context.Context, s bus.Store, a Args, actor string) (bus.PostResult, error) {
	var zero bus.PostResult
	target, text := a.At(1), a.At(2)
	if target == "" || len(a.Pos) > 3 || (len(a.Pos) < 3 && !a.Has("file")) {
		return zero, mission.Problem("usage", "%s CHANNEL|ID TEXT (or --file F)", a.At(0))
	}
	if _, supplied := a.Flags["file"]; supplied {
		body, err := ledger.BoundedFile(a.Get("file"), 1<<20)
		if err != nil {
			return zero, err
		}
		if text != "" {
			text += "\n"
		}
		text += string(body)
	}
	in := bus.PostInput{Author: actor, Text: text, IdempotencyKey: a.Get("idempotency-key")}
	for _, path := range a.Flags["attach"] {
		file, err := attachFile(path)
		if err != nil {
			return zero, err
		}
		in.Attachments = append(in.Attachments, file)
	}
	if a.At(0) == "reply" || decimal(target) {
		id, err := positiveID(target, "message id")
		if err != nil {
			return zero, err
		}
		thread, err := s.Read(ctx, bus.ReadFilter{Thread: id})
		if err != nil {
			return zero, err
		}
		root := thread[0].ID
		in.Re, in.Channel = root, thread[0].Channel
		if a.At(0) == "reply" {
			in.ReplyTo = id
		}
		if !slices.Contains(a.Flags["label"], "kind=answer") && bus.AnswersInChat(actor, in.Channel, thread) {
			in.Re, in.ReplyTo = 0, 0
			if id != root {
				in.ReplyTo = id
			}
		}
	} else {
		in.Channel = target
	}
	labels, err := postLabels(a.Flags["label"])
	if err != nil {
		return zero, err
	}
	in.Labels = labels
	in.Reserved = labels["mission.reason"] != ""
	actors, err := s.Actors(ctx)
	if err != nil {
		return zero, err
	}
	in.Mentions, err = bus.ResolveMentions(in.Channel, actor, text, actors)
	if err != nil {
		return zero, err
	}
	_, hasVerdict := labels["verdict"]
	if len(a.Flags["evidence"]) > 0 || labels["kind"] == "verdict" || hasVerdict {
		return review.MissionPost(ctx, s, in, a.Flags["evidence"], func() (review.Records, error) {
			return openLedger(statePath(a), "mission "+a.At(0))
		})
	}
	return decisionBus{Store: s, Args: a}.Post(ctx, in)
}

func attachFile(path string) (bus.AttachmentInput, error) {
	if st, err := os.Stat(path); err == nil && st.Size() > bus.MaxAttachmentSize {
		return bus.AttachmentInput{}, fmt.Errorf("%w: %s is %d bytes; the limit is %d", bus.ErrTooLarge, path, st.Size(), bus.MaxAttachmentSize)
	}
	data, err := ledger.BoundedFile(path, bus.MaxAttachmentSize)
	if err != nil {
		return bus.AttachmentInput{}, mission.Problem("usage", "--attach %s: %v", path, err)
	}
	return bus.AttachmentInput{Name: filepath.Base(path), Data: data}, nil
}

func runUnfurl(ctx context.Context, s missionBus, a Args, out busResponse) error {
	if len(a.Pos) != 2 {
		return mission.Problem("usage", "unfurl URL [--fresh]")
	}
	r := unfurl.New(s, s)
	if a.Has("fresh") {
		r.TTL = 0
	}
	card, err := r.Unfurl(ctx, a.At(1))
	out["unfurl"] = card
	return err
}

func runAttachment(ctx context.Context, s missionBus, a Args, out busResponse) error {
	if a.At(1) != "get" || len(a.Pos) != 3 {
		return mission.Problem("usage", "attachment get ID|SHA256 [--output PATH]")
	}
	att, path, err := s.Attachment(ctx, a.At(2))
	if err != nil {
		return err
	}
	if dst := a.Get("output"); dst != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return err
		}
		path = dst
	}
	out["attachment"], out["path"] = att, path
	return nil
}

func cliReadFilter(a Args) (bus.ReadFilter, error) {
	f := bus.ReadFilter{Author: a.Get("by"), Text: a.Get("text")}
	if len(a.Pos) > 2 {
		return f, mission.Problem("usage", "%s [CHANNEL|CHANNEL/|ID]", a.At(0))
	}
	target := a.At(1)
	switch {
	case decimal(target):
		if _, has := a.Flags["re"]; has {
			return f, mission.Problem("usage", "use either a positional thread id or --re ID, not both")
		}
		id, err := positiveID(target, "thread id")
		if err != nil {
			return f, err
		}
		f.Thread = id
	case strings.HasSuffix(target, "/"):
		f.Prefix = strings.TrimSuffix(target, "/")
		if err := bus.ValidChannel(f.Prefix); err != nil {
			return f, err
		}
	case target != "":
		f.Channel = target
		if err := bus.ValidChannel(f.Channel); err != nil {
			return f, err
		}
	}
	if _, has := a.Flags["by"]; has {
		if err := bus.ValidActor(f.Author); err != nil {
			return f, err
		}
	}
	for _, opt := range []struct {
		name string
		dest *int64
	}{{"re", &f.Thread}, {"after", &f.After}, {"before", &f.Before}} {
		if _, has := a.Flags[opt.name]; !has {
			continue
		}
		if opt.name == "after" && a.Get("after") == "0" {
			continue
		}
		id, err := positiveID(a.Get(opt.name), "--"+opt.name)
		if err != nil {
			return f, err
		}
		*opt.dest = id
	}
	if _, has := a.Flags["limit"]; has {
		n, err := strconv.Atoi(a.Get("limit"))
		if err != nil || n <= 0 {
			return f, mission.Problem("usage", "--limit requires a positive integer")
		}
		f.Limit = n
	}
	var err error
	f.LabelKeys, f.Labels, err = busLabels(a.Flags["label"], true)
	return f, err
}

func postLabels(values []string) (map[string]string, error) {
	labels := map[string]string{}
	for _, v := range values {
		k, val, exact := strings.Cut(v, "=")
		if !exact {
			return nil, mission.Problem("usage", "--label on posts requires k=v, got %q", v)
		}
		reserved := k == "mission.reason"
		if err := bus.ValidLabels(map[string]string{k: val}, reserved); err != nil {
			return nil, err
		}
		labels[k] = val
	}
	return labels, nil
}

func busLabels(values []string, reading bool) ([]string, map[string]string, error) {
	var keys []string
	labels := map[string]string{}
	for _, v := range values {
		k, val, exact := strings.Cut(v, "=")
		if !exact && !reading {
			return nil, nil, mission.Problem("usage", "--label on posts requires k=v, got %q", v)
		}
		if err := bus.ValidLabels(map[string]string{k: val}, reading); err != nil {
			return nil, nil, err
		}
		if exact {
			labels[k] = val
		} else {
			keys = append(keys, k)
		}
	}
	return keys, labels, nil
}

func readNext(base string, a Args, f bus.ReadFilter) string {
	next := base + " read"
	if target := a.At(1); target != "" {
		next += " " + ledger.ShellQuote(target)
	}
	for _, flag := range []string{"re", "by", "label", "text", "limit"} {
		for _, v := range a.Flags[flag] {
			next += " --" + flag + " " + ledger.ShellQuote(v)
		}
	}
	if f.After > 0 {
		next += " --after " + strconv.FormatInt(f.After, 10)
	}
	if f.Before > 0 {
		next += " --before " + strconv.FormatInt(f.Before, 10)
	}
	if a.Has("mark") {
		next += " --mark"
	}
	return next
}

func decimal(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

func positiveID(s, label string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, mission.Problem("usage", "%s requires a positive message id, got %q", label, s)
	}
	return id, nil
}

func jsonList[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}
