package httpbus

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/clock"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/usage"
)

// Backend is what the handler serves: the bus port plus the extras the CLI
// and the holotable use. sqlitebus and pgbus both satisfy it.
type Backend interface {
	bus.Store
	bus.Links
	bus.UnfurlCache
	bus.UnfurlHider
	blob.Store
	missions.Missions
	missions.Outbox
	missions.Repos
	missions.Projects
	bus.Archiver
	usage.Store
	Attachment(ctx context.Context, ref string) (bus.Attachment, string, error)
	SetPresence(ctx context.Context, actor string, ttl time.Duration) error
	Live(ctx context.Context, actor string) (bool, error)
	Beat(ctx context.Context, run string, at time.Time) error
	LastBeat(ctx context.Context, run string) (time.Time, bool, error)
}

// Bucket is a Backend whose attachment bytes live in an object store that
// clients reach directly through presigned URLs.
type Bucket interface {
	Stored() bool
	PresignBlob(method, sha string) (string, http.Header, error)
	PostStored(ctx context.Context, in bus.PostInput, files []bus.Attachment) (bus.PostResult, error)
}

// Admin is the principal that may act as anyone and drive bridge state.
const Admin = "*"

// Handler serves a Backend. Tokens maps a principal to its bearer token: a
// user principal (ana) acts as ana and ana/*, an agent principal (ana/captain)
// only as itself, and Admin as anyone.
type Handler struct {
	Backend Backend
	Tokens  map[string]string
	// Wake runs after a committed post, edit, delete or reaction, with the
	// author; the cloud uses it to start dispatch and Slack sync.
	Wake func(actor string)
	// MaxWait caps a long-poll; zero means MaxWait.
	MaxWait time.Duration
}

var calls = func() map[string]method {
	all := methods()
	maps.Copy(all, missionMethods())
	maps.Copy(all, usageMethods())
	return all
}()

type method struct {
	run   func(ctx context.Context, h *Handler, p string, raw json.RawMessage) (any, error)
	admin bool
	wakes bool
}

func call[A any](admin, wakes bool, fn func(ctx context.Context, h *Handler, p string, a A) (any, error)) method {
	return method{admin: admin, wakes: wakes, run: func(ctx context.Context, h *Handler, p string, raw json.RawMessage) (any, error) {
		var a A
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, fmt.Errorf("%w: arguments: %v", bus.ErrInvalid, err)
			}
		}
		return fn(ctx, h, p, a)
	}}
}

// Allowed reports whether principal p may act as actor.
func Allowed(p, actor string) bool {
	return p == Admin || actor == p || (!bus.IsAgent(p) && strings.HasPrefix(actor, p+"/"))
}

func as(p, actor string) error {
	if actor == "" || Allowed(p, actor) {
		return nil
	}
	return fmt.Errorf("%w: this token may not act as %s", bus.ErrForbidden, actor)
}

func (h *Handler) principal(r *http.Request) (string, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return "", false
	}
	given := sha256.Sum256([]byte(token))
	found := ""
	for p, t := range h.Tokens {
		want := sha256.Sum256([]byte(t))
		if subtle.ConstantTimeCompare(given[:], want[:]) == 1 && t != "" {
			found = p
		}
	}
	return found, found != ""
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		w.Write([]byte("ok\n"))
		return
	}
	p, ok := h.principal(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, wireError{Code: "unauthorized", Message: "a bearer token from MISSION_BUS_TOKEN is required"})
		return
	}
	if name, ok := strings.CutPrefix(r.URL.Path, "/v1/call/"); ok && r.Method == http.MethodPost {
		h.serveCall(w, r, p, name)
		return
	}
	if sha, ok := strings.CutPrefix(r.URL.Path, "/v1/blobs/"); ok {
		h.serveBlob(w, r, sha)
		return
	}
	writeJSON(w, http.StatusNotFound, wireError{Code: "not_found", Message: r.Method + " " + r.URL.Path})
}

func (h *Handler) serveCall(w http.ResponseWriter, r *http.Request, p, name string) {
	m, ok := calls[name]
	if !ok {
		writeJSON(w, http.StatusNotFound, wireError{Code: "not_found", Message: "no method " + name})
		return
	}
	if m.admin && p != Admin {
		writeError(w, fmt.Errorf("%w: %s needs the admin token", bus.ErrForbidden, name))
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, callLimit(name)))
	if err != nil {
		writeError(w, err)
		return
	}
	out, err := m.run(r.Context(), h, p, raw)
	if err != nil {
		writeError(w, err)
		return
	}
	if m.wakes && h.Wake != nil {
		h.Wake(wakeActor(out))
	}
	writeJSON(w, http.StatusOK, out)
}

func wakeActor(out any) string {
	switch v := out.(type) {
	case bus.PostResult:
		if !v.Duplicate {
			return v.Message.Author
		}
	case bus.Message:
		return v.Author
	}
	return ""
}

func (h *Handler) serveBlob(w http.ResponseWriter, r *http.Request, sha string) {
	switch r.Method {
	case http.MethodPut:
		data, err := io.ReadAll(io.LimitReader(r.Body, bus.MaxAttachmentSize+1))
		if err == nil && len(data) > bus.MaxAttachmentSize {
			err = fmt.Errorf("%w: the limit is %d bytes", bus.ErrTooLarge, bus.MaxAttachmentSize)
		}
		if err == nil {
			err = h.Backend.Put(r.Context(), sha, data)
		}
		if err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodGet, http.MethodHead:
		path, err := h.Backend.Path(r.Context(), sha)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, path)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, wireError{Code: "invalid", Message: r.Method})
	}
}

func writeError(w http.ResponseWriter, err error) {
	e, status := encodeError(err)
	writeJSON(w, status, e)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (h *Handler) wait(ctx context.Context, a waitArgs) (waitResult, error) {
	limit := h.MaxWait
	if limit <= 0 {
		limit = MaxWait
	}
	timeout := min(time.Duration(a.TimeoutMS)*time.Millisecond, limit)
	if timeout <= 0 {
		timeout = limit
	}
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	wait := h.Backend.Wait
	if a.Rev {
		wait = h.Backend.WaitRev
	}
	cursor, err := wait(wctx, a.After)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return waitResult{Timeout: true}, nil
	}
	return waitResult{Cursor: cursor}, err
}

func (h *Handler) post(ctx context.Context, p string, a postArgs) (any, error) {
	if err := as(p, a.In.Author); err != nil {
		return nil, err
	}
	if len(a.Files) > bus.MaxAttachments {
		return nil, fmt.Errorf("%w: %d attachments; a message carries at most %d", bus.ErrInvalid, len(a.Files), bus.MaxAttachments)
	}
	a.In.Attachments = nil
	if b, ok := h.Backend.(Bucket); ok && b.Stored() {
		files := make([]bus.Attachment, len(a.Files))
		for i, f := range a.Files {
			files[i] = bus.Attachment{Name: f.Name, ContentType: f.ContentType, SHA256: f.SHA256}
		}
		return b.PostStored(ctx, a.In, files)
	}
	for _, f := range a.Files {
		path, err := h.Backend.Path(ctx, f.SHA256)
		if err != nil {
			return nil, fmt.Errorf("%w: upload %s before posting it: %v", bus.ErrInvalid, f.Name, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		a.In.Attachments = append(a.In.Attachments, bus.AttachmentInput{Name: f.Name, ContentType: f.ContentType, Data: data})
	}
	return h.Backend.Post(ctx, a.In)
}

func methods() map[string]method {
	return map[string]method{
		"post": call(false, true, func(ctx context.Context, h *Handler, p string, a postArgs) (any, error) { return h.post(ctx, p, a) }),
		"presign": call(false, false, func(ctx context.Context, h *Handler, p string, a presignArgs) (any, error) {
			if a.Method != http.MethodGet && a.Method != http.MethodPut {
				return nil, fmt.Errorf("%w: presign %q (want GET or PUT)", bus.ErrInvalid, a.Method)
			}
			b, ok := h.Backend.(Bucket)
			if !ok || !b.Stored() {
				return presigned{}, nil
			}
			u, header, err := b.PresignBlob(a.Method, a.SHA256)
			return presigned{URL: u, Header: header}, err
		}),
		"whoami": call(false, false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) { return p, nil }),
		"read": call(false, false, func(ctx context.Context, h *Handler, p string, f bus.ReadFilter) (any, error) {
			return h.Backend.Read(ctx, f)
		}),
		"channels": call(false, false, func(ctx context.Context, h *Handler, p string, f bus.ChannelFilter) (any, error) {
			if err := as(p, f.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Channels(ctx, f)
		}),
		"create_channel": call(false, false, func(ctx context.Context, h *Handler, p string, a channelArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return nil, h.Backend.CreateChannel(ctx, a.Path, a.Private, a.Actor)
		}),
		"archive_channel": call(false, false, func(ctx context.Context, h *Handler, p string, a archiveArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return nil, h.Backend.ArchiveChannel(ctx, a.Actor, a.Path, a.Archived)
		}),
		"actors": call(false, false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) { return h.Backend.Actors(ctx) }),
		"register_actor": call(false, false, func(ctx context.Context, h *Handler, p string, a registerArgs) (any, error) {
			if err := as(p, a.ID); err != nil {
				return nil, err
			}
			return nil, h.Backend.RegisterActor(ctx, a.ID, a.Name)
		}),
		"inbox": call(false, false, func(ctx context.Context, h *Handler, p string, q bus.InboxQuery) (any, error) {
			if err := as(p, q.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Inbox(ctx, q)
		}),
		"follow": call(false, false, func(ctx context.Context, h *Handler, p string, a followArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return nil, h.Backend.Follow(ctx, a.Actor, a.Target)
		}),
		"unfollow": call(false, false, func(ctx context.Context, h *Handler, p string, a followArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return nil, h.Backend.Unfollow(ctx, a.Actor, a.Target)
		}),
		"follows": call(false, false, func(ctx context.Context, h *Handler, p string, a followArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Follows(ctx, a.Actor)
		}),
		"watches": call(false, false, func(ctx context.Context, h *Handler, p string, a followArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Watches(ctx, a.Actor)
		}),
		"snooze": call(false, false, func(ctx context.Context, h *Handler, p string, a triageArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Snooze(ctx, a.Actor, a.IDs, a.Until)
		}),
		"done": call(false, false, func(ctx context.Context, h *Handler, p string, a triageArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Done(ctx, a.Actor, a.IDs, a.Done)
		}),
		"search": call(false, false, func(ctx context.Context, h *Handler, p string, q bus.SearchQuery) (any, error) {
			return h.Backend.Search(ctx, q)
		}),
		"mark_read": call(false, false, func(ctx context.Context, h *Handler, p string, a actorIDs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.MarkRead(ctx, a.Actor, a.IDs)
		}),
		"mark_unread": call(false, false, func(ctx context.Context, h *Handler, p string, a actorIDs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.MarkUnread(ctx, a.Actor, a.IDs)
		}),
		"mark_read_through": call(false, false, func(ctx context.Context, h *Handler, p string, a actorID) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.MarkReadThrough(ctx, a.Actor, a.ID)
		}),
		"set_read_position": call(false, false, func(ctx context.Context, h *Handler, p string, a channelArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return nil, h.Backend.SetReadPosition(ctx, a.Actor, a.Path, a.Last)
		}),
		"read_positions": call(false, false, func(ctx context.Context, h *Handler, p string, a actorID) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.ReadPositions(ctx, a.Actor)
		}),
		"head": call(false, false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) { return h.Backend.Head(ctx) }),
		"rev":  call(false, false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) { return h.Backend.Rev(ctx) }),
		"wait": call(false, false, func(ctx context.Context, h *Handler, p string, a waitArgs) (any, error) { return h.wait(ctx, a) }),
		"edit": call(false, true, func(ctx context.Context, h *Handler, p string, a editArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Edit(ctx, a.Actor, a.ID, a.Text, a.IfRevision)
		}),
		"delete": call(false, true, func(ctx context.Context, h *Handler, p string, a actorID) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Delete(ctx, a.Actor, a.ID)
		}),
		"react": call(false, true, func(ctx context.Context, h *Handler, p string, a reactArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.React(ctx, a.Actor, a.ID, a.Emoji, a.Remove)
		}),
		"typing": call(false, false, func(ctx context.Context, h *Handler, p string, a channelArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return nil, h.Backend.Typing(ctx, a.Actor, a.Path, a.Thread)
		}),
		"typers": call(false, false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) { return h.Backend.Typers(ctx) }),
		"label": call(false, true, func(ctx context.Context, h *Handler, p string, a labelArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.Label(ctx, a.Actor, a.ID, a.Label, a.On)
		}),
		"changes": call(false, false, func(ctx context.Context, h *Handler, p string, a cursorArgs) (any, error) {
			return h.Backend.Changes(ctx, a.After, a.Limit)
		}),
		"schedule": call(false, false, func(ctx context.Context, h *Handler, p string, in bus.ScheduleInput) (any, error) {
			if err := as(p, in.Author); err != nil {
				return nil, err
			}
			return h.Backend.Schedule(ctx, in)
		}),
		"schedules": call(false, false, func(ctx context.Context, h *Handler, p string, f bus.ScheduleFilter) (any, error) {
			return h.Backend.Schedules(ctx, f)
		}),
		"cancel_schedule": call(false, false, func(ctx context.Context, h *Handler, p string, a actorID) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return h.Backend.CancelSchedule(ctx, a.Actor, a.ID)
		}),
		"send_due": call(false, true, func(ctx context.Context, h *Handler, p string, a timeArgs) (any, error) {
			now := clock.Now()
			if p == Admin && !a.Now.IsZero() {
				now = a.Now
			}
			return h.Backend.SendDue(ctx, now)
		}),
		"link_slack": call(true, false, func(ctx context.Context, h *Handler, p string, l bus.SlackLink) (any, error) {
			return nil, h.Backend.LinkSlack(ctx, l)
		}),
		"slack_link_by_ts": call(false, false, func(ctx context.Context, h *Handler, p string, a slackArgs) (any, error) {
			return h.Backend.SlackLinkByTS(ctx, a.Channel, a.TS)
		}),
		"slack_link_by_message": call(false, false, func(ctx context.Context, h *Handler, p string, a slackArgs) (any, error) {
			return h.Backend.SlackLinkByMessage(ctx, a.ID)
		}),
		"slack_cursor": call(false, false, func(ctx context.Context, h *Handler, p string, _ struct{}) (any, error) {
			return h.Backend.SlackCursor(ctx)
		}),
		"set_slack_cursor": call(true, false, func(ctx context.Context, h *Handler, p string, a slackArgs) (any, error) {
			return nil, h.Backend.SetSlackCursor(ctx, a.Seq)
		}),
		"put_link": call(true, false, func(ctx context.Context, h *Handler, p string, l bus.Link) (any, error) {
			return nil, h.Backend.PutLink(ctx, l)
		}),
		"link_by_key": call(false, false, func(ctx context.Context, h *Handler, p string, a linkArgs) (any, error) {
			return h.Backend.LinkByKey(ctx, a.System, a.Key)
		}),
		"link_by_message": call(false, false, func(ctx context.Context, h *Handler, p string, a linkArgs) (any, error) {
			return h.Backend.LinkByMessage(ctx, a.System, a.Message)
		}),
		"sync_cursor": call(false, false, func(ctx context.Context, h *Handler, p string, a linkArgs) (any, error) {
			return h.Backend.SyncCursor(ctx, a.System, a.Name)
		}),
		"set_sync_cursor": call(true, false, func(ctx context.Context, h *Handler, p string, a linkArgs) (any, error) {
			return nil, h.Backend.SetSyncCursor(ctx, a.System, a.Name, a.Value)
		}),
		"cached_unfurl": call(false, false, func(ctx context.Context, h *Handler, p string, a urlArgs) (any, error) {
			return h.Backend.CachedUnfurl(ctx, a.URL)
		}),
		"save_unfurl": call(false, false, func(ctx context.Context, h *Handler, p string, u bus.Unfurl) (any, error) {
			return nil, h.Backend.SaveUnfurl(ctx, u)
		}),
		"hide_unfurls": call(false, false, func(ctx context.Context, h *Handler, p string, a actorID) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return nil, h.Backend.HideUnfurls(ctx, a.Actor, a.ID)
		}),
		"hidden_unfurls": call(false, false, func(ctx context.Context, h *Handler, p string, a actorIDs) (any, error) {
			return h.Backend.HiddenUnfurls(ctx, a.IDs)
		}),
		"attachment": call(false, false, func(ctx context.Context, h *Handler, p string, a refArgs) (any, error) {
			att, _, err := h.Backend.Attachment(ctx, a.Ref)
			return att, err
		}),
		"set_presence": call(false, false, func(ctx context.Context, h *Handler, p string, a presenceArgs) (any, error) {
			if err := as(p, a.Actor); err != nil {
				return nil, err
			}
			return nil, h.Backend.SetPresence(ctx, a.Actor, a.TTL)
		}),
		"live": call(false, false, func(ctx context.Context, h *Handler, p string, a presenceArgs) (any, error) {
			return h.Backend.Live(ctx, a.Actor)
		}),
		"beat": call(false, false, func(ctx context.Context, h *Handler, p string, a beatArgs) (any, error) {
			return nil, h.Backend.Beat(ctx, a.Run, a.At)
		}),
		"last_beat": call(false, false, func(ctx context.Context, h *Handler, p string, a beatArgs) (any, error) {
			at, ok, err := h.Backend.LastBeat(ctx, a.Run)
			return beatResult{At: at, OK: ok}, err
		}),
	}
}
