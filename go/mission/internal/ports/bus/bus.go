package bus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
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
	ErrTooLarge       = errors.New("bus: attachment too large")
	ErrForbidden      = errors.New("bus: forbidden")
	ErrConflict       = errors.New("bus: revision conflict")
	ErrMoved          = errors.New("bus: moved")
)

func Refusal(err error) bool {
	var conflict *IdempotencyConflict
	if errors.As(err, &conflict) {
		return true
	}
	for _, known := range []error{ErrInvalid, ErrNotFound, ErrUnknownMention, ErrReservedLabel, ErrSchemaTooNew, ErrTooLarge, ErrForbidden, ErrConflict, ErrMoved} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// MaxAttachmentSize caps one attachment; MaxAttachments caps one message.
const (
	MaxAttachmentSize = 25 << 20
	MaxAttachments    = 10
)

const AnyRevision int64 = -1

const TypingTTL = 5 * time.Second

type Typer struct {
	Actor   string    `json:"actor"`
	Channel string    `json:"channel"`
	Thread  int64     `json:"thread,omitempty"`
	Until   time.Time `json:"until"`
}

func ValidTyping(actor, channel string, thread int64) error {
	if err := ValidActor(actor); err != nil {
		return err
	}
	if err := ValidChannel(channel); err != nil {
		return err
	}
	if thread < 0 {
		return fmt.Errorf("%w: thread %d", ErrInvalid, thread)
	}
	return nil
}

type IdempotencyConflict struct{ OriginalID int64 }

func (e *IdempotencyConflict) Error() string {
	return fmt.Sprintf("idempotency key already used by message %d with a different payload", e.OriginalID)
}

type Actor struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	FirstSeen time.Time  `json:"first_seen"`
	LastSeen  time.Time  `json:"last_seen"`
	LiveUntil *time.Time `json:"live_until,omitempty"`
}

type Channel struct {
	Path       string     `json:"path"`
	Private    bool       `json:"private"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	LastID     int64      `json:"last_id"`
	Count      int64      `json:"count"`
	Unread     int64      `json:"unread"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	ArchivedBy string     `json:"archived_by,omitempty"`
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
	Attachments    []Attachment        `json:"attachments,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
	Revision       int64               `json:"revision,omitempty"`
	EditedAt       *time.Time          `json:"edited_at,omitempty"`
	DeletedAt      *time.Time          `json:"deleted_at,omitempty"`
	Reactions      map[string][]string `json:"reactions,omitempty"`
}

// Attachment is an immutable file on a message. Its bytes are addressed by SHA256.
type Attachment struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
}

// AttachmentInput is a file to post. An empty ContentType is detected from Name and Data.
type AttachmentInput struct {
	Name        string
	ContentType string
	Data        []byte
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
	Unfollowed     bool
	Mirrored       bool
	Attachments    []AttachmentInput
}

type PostResult struct {
	Message   Message `json:"message"`
	Duplicate bool    `json:"duplicate"`
}

type Change struct {
	Seq     int64     `json:"seq"`
	Message int64     `json:"message"`
	Kind    string    `json:"kind"`
	Actor   string    `json:"actor,omitempty"`
	At      time.Time `json:"at"`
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
	Snoozed *time.Time `json:"snoozed_until,omitempty"`
	DoneAt  *time.Time `json:"done_at,omitempty"`
}

type InboxQuery struct {
	Actor      string
	UnreadOnly bool
	Tags       bool
	Reason     string
	After      int64
	Limit      int
	Snoozed    bool
	Done       bool
}

type FollowTarget struct {
	Channel string `json:"channel,omitempty"`
	Thread  int64  `json:"thread,omitempty"`
}

const (
	SlackOriginSlack = "slack"
	SlackOriginBus   = "bus"
)

type SlackLink struct {
	Message int64  `json:"message"`
	Channel string `json:"channel"`
	TS      string `json:"ts"`
	Origin  string `json:"origin"`
}

func ValidSlackLink(l SlackLink) error {
	if l.Message <= 0 || l.Channel == "" || l.TS == "" || (l.Origin != SlackOriginSlack && l.Origin != SlackOriginBus) {
		return fmt.Errorf("%w: slack link %+v", ErrInvalid, l)
	}
	return nil
}

type Archiver interface {
	ArchiveChannel(ctx context.Context, actor, path string, archived bool) error
}

type Store interface {
	Post(ctx context.Context, in PostInput) (PostResult, error)
	Read(ctx context.Context, f ReadFilter) ([]Message, error)
	Channels(ctx context.Context, f ChannelFilter) ([]Channel, error)
	CreateChannel(ctx context.Context, path string, private bool, actor string) error
	Actors(ctx context.Context) ([]Actor, error)
	RegisterActor(ctx context.Context, id, name string) error
	Inbox(ctx context.Context, q InboxQuery) ([]InboxEntry, error)
	Follow(ctx context.Context, actor string, t FollowTarget) error
	Unfollow(ctx context.Context, actor string, t FollowTarget) error
	Follows(ctx context.Context, actor string) ([]FollowTarget, error)
	Watches(ctx context.Context, actor string) ([]FollowTarget, error)
	Hold(ctx context.Context, actor string, thread int64, holder string) error
	Addressee(ctx context.Context, author, channel string, thread int64) (string, error)
	MarkRead(ctx context.Context, actor string, ids []int64) (int, error)
	MarkReadThrough(ctx context.Context, actor string, through int64) (int, error)
	MarkUnread(ctx context.Context, actor string, ids []int64) (int, error)
	Snooze(ctx context.Context, actor string, ids []int64, until time.Time) (int, error)
	Done(ctx context.Context, actor string, ids []int64, done bool) (int, error)
	SetReadPosition(ctx context.Context, actor, channel string, lastReadID int64) error
	ReadPositions(ctx context.Context, actor string) ([]ReadPosition, error)
	Head(ctx context.Context) (int64, error)
	Wait(ctx context.Context, after int64) (int64, error)
	Rev(ctx context.Context) (int64, error)
	WaitRev(ctx context.Context, after int64) (int64, error)
	Edit(ctx context.Context, actor string, id int64, text string, ifRevision int64) (Message, error)
	Delete(ctx context.Context, actor string, id int64) (Message, error)
	React(ctx context.Context, actor string, id int64, emoji string, remove bool) (Message, error)
	Typing(ctx context.Context, actor, channel string, thread int64) error
	Typers(ctx context.Context) ([]Typer, error)
	Label(ctx context.Context, actor string, id int64, label string, on bool) (Message, error)
	Changes(ctx context.Context, after int64, limit int) ([]Change, error)
	Search(ctx context.Context, q SearchQuery) ([]SearchHit, error)
	Schedule(ctx context.Context, in ScheduleInput) (Schedule, error)
	Schedules(ctx context.Context, f ScheduleFilter) ([]Schedule, error)
	CancelSchedule(ctx context.Context, actor string, id int64) (Schedule, error)
	SendDue(ctx context.Context, now time.Time) (int, error)
	LinkSlack(ctx context.Context, l SlackLink) error
	SlackLinkByTS(ctx context.Context, channel, ts string) (SlackLink, error)
	SlackLinkByMessage(ctx context.Context, id int64) (SlackLink, error)
	SlackCursor(ctx context.Context) (int64, error)
	SetSlackCursor(ctx context.Context, seq int64) error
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

func (m Message) ReactedBy(actor string) bool {
	for emoji, actors := range m.Reactions {
		if emoji != "eyes" && slices.Contains(actors, actor) {
			return true
		}
	}
	return false
}

func IsAgent(actor string) bool { return strings.Contains(actor, "/") }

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

// ParseLabel splits LABEL or LABEL=VALUE into one label a user may set.
func ParseLabel(label string) (string, string, error) {
	k, v, _ := strings.Cut(strings.TrimSpace(label), "=")
	if err := ValidLabels(map[string]string{k: v}, false); err != nil {
		return "", "", err
	}
	return k, v, nil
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

// PrepareAttachments validates files to post and describes each one, in order.
// The result has no IDs; a store assigns them.
func PrepareAttachments(in []AttachmentInput) ([]Attachment, error) {
	if len(in) > MaxAttachments {
		return nil, fmt.Errorf("%w: %d attachments; a message carries at most %d", ErrInvalid, len(in), MaxAttachments)
	}
	out := make([]Attachment, len(in))
	for i, a := range in {
		if a.Name == "" || a.Name == "." || a.Name == ".." || strings.ContainsAny(a.Name, "/\\\n\r") {
			return nil, fmt.Errorf("%w: attachment name %q", ErrInvalid, a.Name)
		}
		if len(a.Data) > MaxAttachmentSize {
			return nil, fmt.Errorf("%w: %s is %d bytes; the limit is %d", ErrTooLarge, a.Name, len(a.Data), MaxAttachmentSize)
		}
		ct := a.ContentType
		if ct == "" {
			ct = mime.TypeByExtension(filepath.Ext(a.Name))
		}
		if ct == "" {
			ct = http.DetectContentType(a.Data)
		}
		sum := sha256.Sum256(a.Data)
		out[i] = Attachment{Name: a.Name, ContentType: ct, Size: int64(len(a.Data)), SHA256: hex.EncodeToString(sum[:])}
	}
	return out, nil
}

// PayloadKey is what an idempotency key binds: the same key with a different
// payload is a conflict. Attachments count by name and content.
func PayloadKey(channel string, root int64, text string, files []Attachment) string {
	key := fmt.Sprintf("%s\x00%d\x00%s", channel, root, text)
	for _, f := range files {
		key += "\x00" + f.Name + "\x00" + f.SHA256
	}
	return key
}
