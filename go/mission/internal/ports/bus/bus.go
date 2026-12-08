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
	// ErrNotFound reports a referenced message or channel that does not exist.
	ErrNotFound = errors.New("bus: not found")
	// ErrUnknownMention reports a mention that does not resolve to a seen actor.
	ErrUnknownMention = errors.New("unknown mention")
	// ErrReservedLabel reports a mission.* label on a post that is not Reserved.
	ErrReservedLabel = errors.New("bus: reserved label")
	// ErrSchemaTooNew reports a store written by a newer schema than this build knows.
	ErrSchemaTooNew = errors.New("bus: schema too new")
)

// IdempotencyConflict reports a key reused with a different post payload.
type IdempotencyConflict struct{ OriginalID int64 }

func (e *IdempotencyConflict) Error() string {
	return fmt.Sprintf("idempotency key already used by message %d with a different payload", e.OriginalID)
}

// Actor is one participant: `<user>` or `<user>/<profile>`.
type Actor struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// Channel is a slash-separated path such as `general` or `m/dotfiles/bus-store`.
type Channel struct {
	Path string `json:"path"`
	// Private hides the channel from default listings. It is not access control.
	Private   bool      `json:"private"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	// LastID is the newest message id in the channel, 0 when empty.
	LastID int64 `json:"last_id"`
	// Count is the number of messages in the channel.
	Count int64 `json:"count"`
	// Unread counts messages after the requested actor's channel read position.
	Unread int64 `json:"unread"`
}

// Message is one post.
type Message struct {
	// ID only increases and may have gaps. Use > to advance a cursor; never expect ID+1.
	ID      int64  `json:"id"`
	Channel string `json:"channel"`
	// Re is the thread root id; 0 for a root message. Threads are one level deep.
	Re int64 `json:"re,omitempty"`
	// ReplyTo is optional quoting context. It does not determine thread membership.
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
// If Re names a thread root, Channel may be omitted and is inherited from it.
// ReplyTo only quotes a message; it never selects a thread or channel.
// A post to an unknown channel creates it; Private applies only then.
type PostInput struct {
	Channel    string
	Private    bool
	Re         int64
	ReplyTo    int64
	Author     string
	AuthorName string
	Text       string
	Labels     map[string]string
	// Mentions contains resolved actor ids only. Store.Post does not parse Text.
	Mentions       []string
	IdempotencyKey string
	// Reserved permits mission.* labels by CLI convention only. It is not stored
	// and does not authorize any operation. Only the mission CLI may set it.
	Reserved bool
}

// PostResult is the stored message. Duplicate is true when the author's key
// and payload match a prior post, and Message is that first message.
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
	// Prefix matches a channel and its descendants, not neighboring paths.
	Prefix string
	// Thread selects the root and replies of the thread containing this message id.
	Thread int64
	Author string
	// Text is a case-sensitive, literal substring.
	Text string
	// Labels match exact values; LabelKeys match any value. All must match.
	Labels    map[string]string
	LabelKeys []string
	After     int64
	Before    int64
	Limit     int
}

// ChannelFilter selects channels. Prefix matches the path itself and every
// path below it (`m/dotfiles` matches `m/dotfiles/bus-store`).
type ChannelFilter struct {
	Prefix         string
	IncludePrivate bool
	// Actor selects whose Unread count to compute. Omit it to leave Unread at 0.
	Actor string
}

// ReadPosition is an actor's high-water mark for one channel, separate from inbox state.
type ReadPosition struct {
	Actor      string    `json:"actor"`
	Channel    string    `json:"channel"`
	LastReadID int64     `json:"last_read_id"`
	UpdatedAt  time.Time `json:"updated_at"`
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
	// Reason keeps only entries with this reason; empty keeps every reason.
	Reason string
	After  int64
	Limit  int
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
	// (author, idempotency key) returns the original if channel, root and text
	// match, or an IdempotencyConflict otherwise.
	Post(ctx context.Context, in PostInput) (PostResult, error)
	// Read returns messages matching f.
	Read(ctx context.Context, f ReadFilter) ([]Message, error)
	// Channels lists channels in path order.
	Channels(ctx context.Context, f ChannelFilter) ([]Channel, error)
	// CreateChannel creates an empty channel. An existing channel is unchanged.
	// Private only affects listings; anyone can read or post to a known path.
	CreateChannel(ctx context.Context, path string, private bool, actor string) error
	// Actors lists every seen actor in id order. There is no registration step.
	Actors(ctx context.Context) ([]Actor, error)
	// Inbox returns one actor's delivered messages.
	Inbox(ctx context.Context, q InboxQuery) ([]InboxEntry, error)
	// Follow subscribes actor to a channel (created when unknown) or a thread
	// (a reply id resolves to its root). Following twice is a no-op.
	Follow(ctx context.Context, actor string, t FollowTarget) error
	// Unfollow removes a follow; a missing follow is a no-op.
	Unfollow(ctx context.Context, actor string, t FollowTarget) error
	// Follows lists current targets: channels by path, then threads by id.
	Follows(ctx context.Context, actor string) ([]FollowTarget, error)
	// MarkRead marks the specified inbox entries as read and returns how many changed.
	MarkRead(ctx context.Context, actor string, ids []int64) (int, error)
	// MarkReadThrough marks entries with message id <= through (all when through is 0).
	MarkReadThrough(ctx context.Context, actor string, through int64) (int, error)
	// MarkUnread clears the read mark on the specified inbox entries.
	MarkUnread(ctx context.Context, actor string, ids []int64) (int, error)
	// SetReadPosition sets or advances a channel cursor. A stale cursor is a no-op.
	SetReadPosition(ctx context.Context, actor, channel string, lastReadID int64) error
	// ReadPositions lists stored positions for actor in channel path order.
	ReadPositions(ctx context.Context, actor string) ([]ReadPosition, error)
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

// ValidReason reports whether r is an inbox reason.
func ValidReason(r string) error {
	switch r {
	case ReasonMention, ReasonThread, ReasonChannel:
		return nil
	}
	return fmt.Errorf("%w: inbox reason %q (want mention, thread, or channel)", ErrInvalid, r)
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
