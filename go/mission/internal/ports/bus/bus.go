// Package bus is the port for the mission message bus: channels, threaded
// messages, actors, mentions, inboxes, and follows.
//
// The shape follows Vercel board, so an external board adapter is another
// implementation of Store rather than a rewrite. The port names domain types
// only; storage (SQL, files, HTTP) stays inside the adapter.
package bus

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ReservedLabelPrefix marks label keys the mission CLI owns. A post may carry
// them only when PostInput.Reserved is set.
const ReservedLabelPrefix = "mission."

// Inbox reasons, strongest first. An actor holds at most one inbox entry per
// message, carrying the strongest reason that applied.
const (
	ReasonMention = "mention"
	ReasonThread  = "thread"
	ReasonChannel = "channel"
)

var (
	// ErrInvalid reports a malformed argument: a bad path, actor, or label.
	ErrInvalid = errors.New("bus: invalid argument")
	// ErrNotFound reports a referenced message that does not exist.
	ErrNotFound = errors.New("bus: not found")
	// ErrReservedLabel reports a mission.* label on a post that is not Reserved.
	ErrReservedLabel = errors.New("bus: reserved label")
	// ErrSchemaTooNew reports a store written by a newer schema than this build knows.
	ErrSchemaTooNew = errors.New("bus: schema too new")
)

// Actor is one participant: `<user>` or `<user>/<profile>`.
type Actor struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// Channel is a slash-separated path such as `general` or `m/dotfiles/bus-store`.
type Channel struct {
	Path      string    `json:"path"`
	Private   bool      `json:"private"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	// LastID is the newest message id in the channel, 0 when empty.
	LastID int64 `json:"last_id"`
	// Count is the number of messages in the channel.
	Count int64 `json:"count"`
}

// Message is one post. ID is monotonic and never reused, so it doubles as the
// read cursor.
type Message struct {
	ID      int64  `json:"id"`
	Channel string `json:"channel"`
	// Re is the thread root id; 0 for a root message.
	Re int64 `json:"re,omitempty"`
	// ReplyTo is the message this one answers directly; 0 when none.
	ReplyTo        int64             `json:"reply_to,omitempty"`
	Author         string            `json:"author"`
	Text           string            `json:"text"`
	Labels         map[string]string `json:"labels,omitempty"`
	Mentions       []string          `json:"mentions,omitempty"`
	IdempotencyKey string            `json:"idempotency_key,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
}

// PostInput describes one post.
//
// Channel may be empty when Re or ReplyTo names a message: the post joins that
// message's channel. ReplyTo alone implies Re (the root of ReplyTo's thread).
// A post to an unknown channel creates it; Private applies only then.
type PostInput struct {
	Channel        string
	Private        bool
	Re             int64
	ReplyTo        int64
	Author         string
	AuthorName     string
	Text           string
	Labels         map[string]string
	Mentions       []string
	IdempotencyKey string
	// Reserved permits mission.* labels. Only the mission CLI sets it.
	Reserved bool
}

// PostResult is the stored message. Duplicate is true when the author's
// idempotency key already existed and Message is that first message.
type PostResult struct {
	Message   Message `json:"message"`
	Duplicate bool    `json:"duplicate"`
}

// ReadFilter selects messages. Zero fields do not filter.
//
// After and Before are exclusive id cursors. With Before and no After the
// newest Limit messages before the cursor are returned; otherwise the oldest
// Limit after After. Results are always in ascending id order.
type ReadFilter struct {
	Channel string
	// Thread selects a root and its replies.
	Thread int64
	Author string
	// Labels must all match.
	Labels map[string]string
	After  int64
	Before int64
	Limit  int
}

// ChannelFilter selects channels. Prefix matches the path itself and every
// path below it (`m/dotfiles` matches `m/dotfiles/bus-store`).
type ChannelFilter struct {
	Prefix         string
	IncludePrivate bool
}

// InboxEntry is one message delivered to an actor.
type InboxEntry struct {
	Actor   string     `json:"actor"`
	Message Message    `json:"message"`
	Reason  string     `json:"reason"`
	ReadAt  *time.Time `json:"read_at,omitempty"`
}

// InboxQuery selects inbox entries in ascending message id order.
type InboxQuery struct {
	Actor      string
	UnreadOnly bool
	After      int64
	Limit      int
}

// FollowTarget is exactly one of a channel path or a thread root id.
type FollowTarget struct {
	Channel string `json:"channel,omitempty"`
	Thread  int64  `json:"thread,omitempty"`
}

// Store is the bus port.
type Store interface {
	// Post stores a message, upserts its author, creates an unknown channel,
	// and fans inbox entries out to mentioned actors and followers. A repeated
	// (author, idempotency key) returns the first message unchanged.
	Post(ctx context.Context, in PostInput) (PostResult, error)
	// Read returns messages matching f.
	Read(ctx context.Context, f ReadFilter) ([]Message, error)
	// Channels lists channels in path order.
	Channels(ctx context.Context, f ChannelFilter) ([]Channel, error)
	// Actors lists every seen actor in id order.
	Actors(ctx context.Context) ([]Actor, error)
	// Inbox returns one actor's delivered messages.
	Inbox(ctx context.Context, q InboxQuery) ([]InboxEntry, error)
	// Follow subscribes actor to a channel (created when unknown) or a thread
	// (a reply id resolves to its root). Following twice is a no-op.
	Follow(ctx context.Context, actor string, t FollowTarget) error
	// Unfollow removes a follow; a missing follow is a no-op.
	Unfollow(ctx context.Context, actor string, t FollowTarget) error
	// MarkRead marks actor's unread inbox entries with message id <= through
	// (every entry when through <= 0) as read and returns how many changed.
	MarkRead(ctx context.Context, actor string, through int64) (int, error)
	// Head is the newest message id in the store, 0 when empty.
	Head(ctx context.Context) (int64, error)
	// Wait blocks until the store holds a message newer than after, then
	// returns the new head. It sees posts from other handles and processes,
	// and returns ctx.Err() when ctx ends first.
	Wait(ctx context.Context, after int64) (int64, error)
	// Close releases the handle.
	Close() error
}

var (
	segment    = `[A-Za-z0-9][A-Za-z0-9._-]*`
	channelRe  = regexp.MustCompile(`^` + segment + `(/` + segment + `)*$`)
	actorRe    = regexp.MustCompile(`^` + segment + `(/` + segment + `)?$`)
	labelKeyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// ValidChannel reports whether p is a channel path.
func ValidChannel(p string) error {
	if !channelRe.MatchString(p) {
		return fmt.Errorf("%w: channel %q", ErrInvalid, p)
	}
	return nil
}

// ValidActor reports whether id is `<user>` or `<user>/<profile>`.
func ValidActor(id string) error {
	if !actorRe.MatchString(id) {
		return fmt.Errorf("%w: actor %q", ErrInvalid, id)
	}
	return nil
}

// ValidLabels checks label keys and values, refusing mission.* unless reserved.
func ValidLabels(labels map[string]string, reserved bool) error {
	for k, v := range labels {
		if !labelKeyRe.MatchString(k) {
			return fmt.Errorf("%w: label key %q", ErrInvalid, k)
		}
		if strings.ContainsAny(v, "\n\r") {
			return fmt.Errorf("%w: label %q value has a newline", ErrInvalid, k)
		}
		if !reserved && strings.HasPrefix(k, ReservedLabelPrefix) {
			return fmt.Errorf("%w: %q", ErrReservedLabel, k)
		}
	}
	return nil
}

var mentionRe = regexp.MustCompile(`(^|[^A-Za-z0-9._/@-])@(` + segment + `(?:/` + segment + `)?)`)

// ParseMentions returns the distinct `@actor` tokens in text, in order. A
// trailing period is not part of the id, so `ping @ana.` mentions `ana`.
func ParseMentions(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range mentionRe.FindAllStringSubmatch(text, -1) {
		id := strings.TrimRight(m[2], ".")
		if id != "" && ValidActor(id) == nil && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// MergeMentions joins explicit mentions with those parsed from text, dropping
// duplicates and the author.
func MergeMentions(author string, explicit []string, text string) ([]string, error) {
	var out []string
	seen := map[string]bool{author: true}
	for _, id := range append(append([]string{}, explicit...), ParseMentions(text)...) {
		if err := ValidActor(id); err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// ValidTarget checks that t names exactly one well-formed target.
func ValidTarget(t FollowTarget) error {
	if (t.Channel == "") == (t.Thread == 0) {
		return fmt.Errorf("%w: follow target needs exactly one of channel or thread", ErrInvalid)
	}
	if t.Channel != "" {
		return ValidChannel(t.Channel)
	}
	if t.Thread < 0 {
		return fmt.Errorf("%w: thread %d", ErrInvalid, t.Thread)
	}
	return nil
}
