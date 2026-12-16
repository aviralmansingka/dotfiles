package bus

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const ReservedLabelPrefix = "mission."

const (
	ReasonMention    = "mention"
	ReasonThread     = "thread"
	ReasonChannel    = "channel"
	ReasonDecision   = "decision"
	ReasonFailure    = "failure"
	ReasonCheckpoint = "checkpoint"
)

var (
	ErrInvalid        = errors.New("bus: invalid argument")
	ErrNotFound       = errors.New("bus: not found")
	ErrUnknownMention = errors.New("unknown mention")
	ErrReservedLabel  = errors.New("bus: reserved label")
	ErrSchemaTooNew   = errors.New("bus: schema too new")
	ErrForbidden      = errors.New("bus: forbidden")
	ErrConflict       = errors.New("bus: revision conflict")
)

const AnyRevision int64 = -1

type IdempotencyConflict struct{ OriginalID int64 }

func (e *IdempotencyConflict) Error() string {
	return fmt.Sprintf("idempotency key already used by message %d with a different payload", e.OriginalID)
}

type Actor struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

type Channel struct {
	Path      string    `json:"path"`
	Private   bool      `json:"private"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	LastID    int64     `json:"last_id"`
	Count     int64     `json:"count"`
	Unread    int64     `json:"unread"`
}

type Message struct {
	ID             int64               `json:"id"`
	Channel        string              `json:"channel"`
	Re             int64               `json:"re,omitempty"`
	ReplyTo        int64               `json:"reply_to,omitempty"`
	Author         string              `json:"author"`
	Text           string              `json:"text"`
	Labels         map[string]string   `json:"labels,omitempty"`
	Mentions       []string            `json:"mentions,omitempty"`
	IdempotencyKey string              `json:"idempotency_key,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
	Revision       int64               `json:"revision,omitempty"`
	EditedAt       *time.Time          `json:"edited_at,omitempty"`
	DeletedAt      *time.Time          `json:"deleted_at,omitempty"`
	Reactions      map[string][]string `json:"reactions,omitempty"`
}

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
	Reserved       bool
}

type PostResult struct {
	Message   Message `json:"message"`
	Duplicate bool    `json:"duplicate"`
}

type ReadFilter struct {
	Channel   string
	Prefix    string
	Thread    int64
	Author    string
	Text      string
	Labels    map[string]string
	LabelKeys []string
	After     int64
	Before    int64
	Limit     int
}

type ChannelFilter struct {
	Prefix         string
	IncludePrivate bool
	Actor          string
}

type ReadPosition struct {
	Actor      string    `json:"actor"`
	Channel    string    `json:"channel"`
	LastReadID int64     `json:"last_read_id"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type InboxEntry struct {
	Actor   string     `json:"actor"`
	Message Message    `json:"message"`
	Reason  string     `json:"reason"`
	ReadAt  *time.Time `json:"read_at,omitempty"`
}

type InboxQuery struct {
	Actor      string
	UnreadOnly bool
	Tags       bool
	Reason     string
	After      int64
	Limit      int
}

type FollowTarget struct {
	Channel string `json:"channel,omitempty"`
	Thread  int64  `json:"thread,omitempty"`
}

type Store interface {
	Post(ctx context.Context, in PostInput) (PostResult, error)
	Read(ctx context.Context, f ReadFilter) ([]Message, error)
	Channels(ctx context.Context, f ChannelFilter) ([]Channel, error)
	CreateChannel(ctx context.Context, path string, private bool, actor string) error
	Actors(ctx context.Context) ([]Actor, error)
	Inbox(ctx context.Context, q InboxQuery) ([]InboxEntry, error)
	Follow(ctx context.Context, actor string, t FollowTarget) error
	Unfollow(ctx context.Context, actor string, t FollowTarget) error
	Follows(ctx context.Context, actor string) ([]FollowTarget, error)
	MarkRead(ctx context.Context, actor string, ids []int64) (int, error)
	MarkReadThrough(ctx context.Context, actor string, through int64) (int, error)
	MarkUnread(ctx context.Context, actor string, ids []int64) (int, error)
	SetReadPosition(ctx context.Context, actor, channel string, lastReadID int64) error
	ReadPositions(ctx context.Context, actor string) ([]ReadPosition, error)
	Head(ctx context.Context) (int64, error)
	Wait(ctx context.Context, after int64) (int64, error)
	Rev(ctx context.Context) (int64, error)
	WaitRev(ctx context.Context, after int64) (int64, error)
	Edit(ctx context.Context, actor string, id int64, text string, ifRevision int64) (Message, error)
	Delete(ctx context.Context, actor string, id int64) (Message, error)
	React(ctx context.Context, actor string, id int64, emoji string, remove bool) (Message, error)
	Close() error
}

var (
	segment    = `[A-Za-z0-9][A-Za-z0-9._-]*`
	channelRe  = regexp.MustCompile(`^` + segment + `(/` + segment + `)*$`)
	actorRe    = regexp.MustCompile(`^` + segment + `(/` + segment + `)?$`)
	labelKeyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func ValidChannel(p string) error {
	if !channelRe.MatchString(p) {
		return fmt.Errorf("%w: channel %q", ErrInvalid, p)
	}
	return nil
}

func ValidActor(id string) error {
	if !actorRe.MatchString(id) {
		return fmt.Errorf("%w: actor %q", ErrInvalid, id)
	}
	return nil
}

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
		if k == "mission.reason" && v != "" && v != ReasonDecision && v != ReasonFailure && v != ReasonCheckpoint {
			return fmt.Errorf("%w: mission.reason %q", ErrInvalid, v)
		}
	}
	return nil
}

func ValidReason(r string) error {
	switch r {
	case ReasonMention, ReasonThread, ReasonChannel, ReasonDecision, ReasonFailure, ReasonCheckpoint:
		return nil
	}
	return fmt.Errorf("%w: inbox reason %q (want mention, thread, channel, decision, failure, or checkpoint)", ErrInvalid, r)
}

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
