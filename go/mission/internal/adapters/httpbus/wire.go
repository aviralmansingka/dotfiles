package httpbus

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

// The API is one JSON call per port method: POST /v1/call/METHOD with the
// arguments as a JSON object, answered by the result or by an error. Blob
// bytes move separately: PUT and GET /v1/blobs/SHA256.
//
// Long-polls are bounded: a wait holds at most MaxWait on the server and
// answers {"timeout": true}; the client asks again until its own context
// ends. That keeps every request under a gateway's request timeout.
const MaxWait = 25 * time.Second

type fileRef struct {
	Name        string `json:"name"`
	ContentType string `json:"content_type,omitempty"`
	SHA256      string `json:"sha256"`
}

type postArgs struct {
	In    bus.PostInput `json:"in"`
	Files []fileRef     `json:"files,omitempty"`
}

type presignArgs struct {
	Method string `json:"method"`
	SHA256 string `json:"sha256"`
}

type presigned struct {
	URL    string      `json:"url,omitempty"`
	Header http.Header `json:"header,omitempty"`
}

type waitArgs struct {
	After     int64 `json:"after"`
	Rev       bool  `json:"rev"`
	TimeoutMS int64 `json:"timeout_ms"`
}

type waitResult struct {
	Cursor  int64 `json:"cursor"`
	Timeout bool  `json:"timeout"`
}

type actorID struct {
	Actor string `json:"actor"`
	ID    int64  `json:"id"`
}

type actorIDs struct {
	Actor string  `json:"actor"`
	IDs   []int64 `json:"ids"`
}

type triageArgs struct {
	Actor string    `json:"actor"`
	IDs   []int64   `json:"ids"`
	Until time.Time `json:"until"`
	Done  bool      `json:"done"`
}

type editArgs struct {
	Actor      string `json:"actor"`
	ID         int64  `json:"id"`
	Text       string `json:"text"`
	IfRevision int64  `json:"if_revision"`
}

type reactArgs struct {
	Actor  string `json:"actor"`
	ID     int64  `json:"id"`
	Emoji  string `json:"emoji"`
	Remove bool   `json:"remove"`
}

type labelArgs struct {
	Actor string `json:"actor"`
	ID    int64  `json:"id"`
	Label string `json:"label"`
	On    bool   `json:"on"`
}

type archiveArgs struct {
	Actor    string `json:"actor"`
	Path     string `json:"path"`
	Archived bool   `json:"archived"`
}

type channelArgs struct {
	Path    string `json:"path"`
	Private bool   `json:"private"`
	Actor   string `json:"actor"`
	Thread  int64  `json:"thread,omitempty"`
	Last    int64  `json:"last,omitempty"`
}

type followArgs struct {
	Actor  string           `json:"actor"`
	Target bus.FollowTarget `json:"target"`
}

type holdArgs struct {
	Actor  string `json:"actor"`
	Thread int64  `json:"thread"`
	Holder string `json:"holder,omitempty"`
}

type addresseeArgs struct {
	Author  string `json:"author"`
	Channel string `json:"channel"`
	Thread  int64  `json:"thread,omitempty"`
}

type registerArgs struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type cursorArgs struct {
	After int64 `json:"after"`
	Limit int   `json:"limit"`
}

type timeArgs struct {
	Now time.Time `json:"now"`
}

type refArgs struct {
	Ref string `json:"ref"`
}

type linkArgs struct {
	System  string `json:"system"`
	Key     string `json:"key"`
	Message int64  `json:"message"`
	Name    string `json:"name"`
	Value   string `json:"value"`
}

type slackArgs struct {
	Channel string `json:"channel"`
	TS      string `json:"ts"`
	ID      int64  `json:"id"`
	Seq     int64  `json:"seq"`
}

type presenceArgs struct {
	Actor string        `json:"actor"`
	TTL   time.Duration `json:"ttl"`
}

type beatArgs struct {
	Run string    `json:"run"`
	At  time.Time `json:"at"`
}

type beatResult struct {
	At time.Time `json:"at"`
	OK bool      `json:"ok"`
}

type urlArgs struct {
	URL string `json:"url"`
}

type wireError struct {
	Code       string `json:"error"`
	Message    string `json:"message"`
	OriginalID int64  `json:"original_id,omitempty"`
}

var codes = []struct {
	code   string
	err    error
	status int
}{
	{"invalid", bus.ErrInvalid, http.StatusBadRequest},
	{"reserved_label", bus.ErrReservedLabel, http.StatusBadRequest},
	{"unknown_mention", bus.ErrUnknownMention, http.StatusBadRequest},
	{"not_found", bus.ErrNotFound, http.StatusNotFound},
	{"forbidden", bus.ErrForbidden, http.StatusForbidden},
	{"conflict", bus.ErrConflict, http.StatusConflict},
	{"too_large", bus.ErrTooLarge, http.StatusRequestEntityTooLarge},
	{"schema_too_new", bus.ErrSchemaTooNew, http.StatusInternalServerError},
}

func encodeError(err error) (wireError, int) {
	var conflict *bus.IdempotencyConflict
	if errors.As(err, &conflict) {
		return wireError{Code: "idempotency_conflict", Message: err.Error(), OriginalID: conflict.OriginalID}, http.StatusConflict
	}
	for _, c := range codes {
		if errors.Is(err, c.err) {
			return wireError{Code: c.code, Message: err.Error()}, c.status
		}
	}
	return wireError{Code: "internal", Message: err.Error()}, http.StatusInternalServerError
}

var ErrUnauthorized = errors.New("bus server: token refused")

func (w wireError) err() error {
	if w.Code == "unauthorized" {
		return fmt.Errorf("%w: %s", ErrUnauthorized, w.Message)
	}
	if w.Code == "idempotency_conflict" {
		return &bus.IdempotencyConflict{OriginalID: w.OriginalID}
	}
	for _, c := range codes {
		if c.code == w.Code {
			rest := strings.TrimPrefix(w.Message, c.err.Error())
			return fmt.Errorf("%w%s", c.err, rest)
		}
	}
	return fmt.Errorf("bus server: %s: %s", w.Code, w.Message)
}
