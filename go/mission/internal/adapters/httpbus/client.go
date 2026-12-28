package httpbus

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
)

// Client is the bus port over HTTPS. Attachment bytes are uploaded before a
// post and cached under Cache when read.
type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
	Cache blob.Store
	Ride  time.Duration
}

const (
	callTimeout = 60 * time.Second
	maxDialWait = 2 * time.Second
	waitGrace   = 10 * time.Second
	rideOut     = 45 * time.Second
)

var errUnreachable = errors.New("bus server unreachable")

func (c *Client) patience() time.Duration { return cmp.Or(c.Ride, rideOut) }

var _ bus.Store = (*Client)(nil)

// IsURL reports whether MISSION_BUS names a remote bus: https://, or http://
// on a loopback host for local servers and tests.
func IsURL(s string) bool {
	if strings.HasPrefix(s, "https://") {
		return true
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
}

// Dial makes a client for base with the token from $MISSION_BUS_TOKEN, else
// from MISSION_BUS_TOKEN= in ~/.config/mission/remote.env.
func Dial(base string, cache blob.Store) (*Client, error) {
	token := os.Getenv("MISSION_BUS_TOKEN")
	if token == "" {
		var err error
		if token, err = RemoteEnv("MISSION_BUS_TOKEN"); err != nil {
			return nil, err
		}
	}
	if token == "" {
		return nil, fmt.Errorf("%w: MISSION_BUS=%s needs MISSION_BUS_TOKEN in the environment or in %s", bus.ErrInvalid, base, RemoteEnvPath())
	}
	return &Client{Base: strings.TrimSuffix(base, "/"), Token: token, HTTP: &http.Client{Transport: transport()}, Cache: cache}, nil
}

func transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 10 * time.Second}
	return t
}

func RemoteEnvPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "mission", "remote.env")
}

func RemoteEnv(key string) (string, error) {
	f, err := os.Open(RemoteEnvPath())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimPrefix(strings.TrimSpace(sc.Text()), "export ")
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			return strings.Trim(v, `"'`), nil
		}
	}
	return "", sc.Err()
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.reach(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", errUnreachable, err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		var e wireError
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout {
			return nil, fmt.Errorf("%w: %s %s: %s", errUnreachable, method, path, resp.Status)
		}
		if json.Unmarshal(data, &e) != nil || e.Code == "" {
			return nil, fmt.Errorf("bus server: %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(data)))
		}
		return nil, e.err()
	}
	return resp, nil
}

func (c *Client) reach(req *http.Request) (*http.Response, error) {
	for wait := 200 * time.Millisecond; ; wait *= 2 {
		resp, err := c.HTTP.Do(req)
		var dial *net.OpError
		if err == nil || !errors.As(err, &dial) || dial.Op != "dial" || wait > maxDialWait || req.Body != nil && req.GetBody == nil {
			return resp, err
		}
		select {
		case <-req.Context().Done():
			return nil, err
		case <-time.After(wait):
		}
		if req.GetBody != nil {
			if req.Body, err = req.GetBody(); err != nil {
				return nil, err
			}
		}
	}
}

func (c *Client) call(ctx context.Context, name string, args, out any) error {
	body, err := json.Marshal(args)
	if err != nil {
		return err
	}
	if name != "wait" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
	}
	resp, err := c.do(ctx, http.MethodPost, "/v1/call/"+name, bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func get[T any](c *Client, ctx context.Context, name string, args any) (T, error) {
	var out T
	err := c.call(ctx, name, args, &out)
	return out, err
}

func (c *Client) Close() error { return nil }

// ServerSendsDue: the server's own clock sends schedules, so a waiting client
// need not drive SendDue.
func (c *Client) ServerSendsDue() bool { return true }

func (c *Client) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	files, err := bus.PrepareAttachments(in.Attachments)
	if err != nil {
		return bus.PostResult{}, err
	}
	args := postArgs{In: in}
	args.In.Attachments = nil
	for i, f := range files {
		if err := c.putBlob(ctx, f.SHA256, in.Attachments[i].Data); err != nil {
			return bus.PostResult{}, err
		}
		args.Files = append(args.Files, fileRef{Name: f.Name, ContentType: f.ContentType, SHA256: f.SHA256})
	}
	return get[bus.PostResult](c, ctx, "post", args)
}

func (c *Client) putBlob(ctx context.Context, sha string, data []byte) error {
	resp, err := c.blob(ctx, http.MethodPut, sha, data)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// blob moves bytes straight to and from the bucket when the server presigns
// one, else through the server.
func (c *Client) blob(ctx context.Context, method, sha string, data []byte) (*http.Response, error) {
	p, err := get[presigned](c, ctx, "presign", presignArgs{Method: method, SHA256: sha})
	if err != nil {
		return nil, err
	}
	if p.URL == "" {
		var body io.Reader
		if data != nil {
			body = bytes.NewReader(data)
		}
		return c.do(ctx, method, "/v1/blobs/"+sha, body)
	}
	var body io.Reader
	if data != nil {
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.URL, body)
	if err != nil {
		return nil, err
	}
	for k := range p.Header {
		req.Header.Set(k, p.Header.Get(k))
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, fmt.Errorf("%w: blob %s", bus.ErrNotFound, sha)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("bucket: %s %s: %s: %s", method, sha, resp.Status, strings.TrimSpace(string(msg)))
	}
	return resp, nil
}

// Health checks that the server answers, without a token.
func (c *Client) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bus server: GET /healthz: %s", resp.Status)
	}
	return nil
}

// Whoami is the principal the server matched the token to.
func (c *Client) Whoami(ctx context.Context) (string, error) {
	return get[string](c, ctx, "whoami", struct{}{})
}

// PresignedURL is the bucket URL the server signs for a blob, or "" when the
// bytes move through the server.
func (c *Client) PresignedURL(ctx context.Context, method, sha string) (string, error) {
	p, err := get[presigned](c, ctx, "presign", presignArgs{Method: method, SHA256: sha})
	return p.URL, err
}

func (c *Client) Read(ctx context.Context, f bus.ReadFilter) ([]bus.Message, error) {
	return get[[]bus.Message](c, ctx, "read", f)
}

func (c *Client) Channels(ctx context.Context, f bus.ChannelFilter) ([]bus.Channel, error) {
	return get[[]bus.Channel](c, ctx, "channels", f)
}

func (c *Client) CreateChannel(ctx context.Context, path string, private bool, actor string) error {
	return c.call(ctx, "create_channel", channelArgs{Path: path, Private: private, Actor: actor}, nil)
}

func (c *Client) ArchiveChannel(ctx context.Context, actor, path string, archived bool) error {
	return c.call(ctx, "archive_channel", archiveArgs{Actor: actor, Path: path, Archived: archived}, nil)
}

func (c *Client) Actors(ctx context.Context) ([]bus.Actor, error) {
	return get[[]bus.Actor](c, ctx, "actors", struct{}{})
}

func (c *Client) RegisterActor(ctx context.Context, id, name string) error {
	return c.call(ctx, "register_actor", registerArgs{ID: id, Name: name}, nil)
}

func (c *Client) Inbox(ctx context.Context, q bus.InboxQuery) ([]bus.InboxEntry, error) {
	return get[[]bus.InboxEntry](c, ctx, "inbox", q)
}

func (c *Client) Follow(ctx context.Context, actor string, t bus.FollowTarget) error {
	return c.call(ctx, "follow", followArgs{Actor: actor, Target: t}, nil)
}

func (c *Client) Unfollow(ctx context.Context, actor string, t bus.FollowTarget) error {
	return c.call(ctx, "unfollow", followArgs{Actor: actor, Target: t}, nil)
}

func (c *Client) Follows(ctx context.Context, actor string) ([]bus.FollowTarget, error) {
	return get[[]bus.FollowTarget](c, ctx, "follows", followArgs{Actor: actor})
}

func (c *Client) Watches(ctx context.Context, actor string) ([]bus.FollowTarget, error) {
	return get[[]bus.FollowTarget](c, ctx, "watches", followArgs{Actor: actor})
}

func (c *Client) Hold(ctx context.Context, actor string, thread int64, holder string) error {
	return c.call(ctx, "hold", holdArgs{Actor: actor, Thread: thread, Holder: holder}, nil)
}

func (c *Client) Addressee(ctx context.Context, author, channel string, thread int64) (string, error) {
	return get[string](c, ctx, "addressee", addresseeArgs{Author: author, Channel: channel, Thread: thread})
}

func (c *Client) Snooze(ctx context.Context, actor string, ids []int64, until time.Time) (int, error) {
	return get[int](c, ctx, "snooze", triageArgs{Actor: actor, IDs: ids, Until: until})
}

func (c *Client) Done(ctx context.Context, actor string, ids []int64, done bool) (int, error) {
	return get[int](c, ctx, "done", triageArgs{Actor: actor, IDs: ids, Done: done})
}

func (c *Client) Search(ctx context.Context, q bus.SearchQuery) ([]bus.SearchHit, error) {
	return get[[]bus.SearchHit](c, ctx, "search", q)
}

func (c *Client) MarkRead(ctx context.Context, actor string, ids []int64) (int, error) {
	return get[int](c, ctx, "mark_read", actorIDs{Actor: actor, IDs: ids})
}

func (c *Client) MarkReadThrough(ctx context.Context, actor string, through int64) (int, error) {
	return get[int](c, ctx, "mark_read_through", actorID{Actor: actor, ID: through})
}

func (c *Client) MarkUnread(ctx context.Context, actor string, ids []int64) (int, error) {
	return get[int](c, ctx, "mark_unread", actorIDs{Actor: actor, IDs: ids})
}

func (c *Client) SetReadPosition(ctx context.Context, actor, channel string, lastReadID int64) error {
	return c.call(ctx, "set_read_position", channelArgs{Actor: actor, Path: channel, Last: lastReadID}, nil)
}

func (c *Client) ReadPositions(ctx context.Context, actor string) ([]bus.ReadPosition, error) {
	return get[[]bus.ReadPosition](c, ctx, "read_positions", actorID{Actor: actor})
}

func (c *Client) Head(ctx context.Context) (int64, error) {
	return get[int64](c, ctx, "head", struct{}{})
}

func (c *Client) Rev(ctx context.Context) (int64, error) {
	return get[int64](c, ctx, "rev", struct{}{})
}

func (c *Client) Wait(ctx context.Context, after int64) (int64, error) {
	return c.wait(ctx, after, false)
}

func (c *Client) WaitRev(ctx context.Context, after int64) (int64, error) {
	return c.wait(ctx, after, true)
}

// wait re-polls the server's bounded wait until a cursor passes after or ctx ends.
func (c *Client) wait(ctx context.Context, after int64, rev bool) (int64, error) {
	var lostAt time.Time
	pause := 250 * time.Millisecond
	for {
		timeout := MaxWait
		if deadline, ok := ctx.Deadline(); ok {
			timeout = min(timeout, time.Until(deadline))
		}
		if timeout <= 0 {
			return 0, context.DeadlineExceeded
		}
		tctx, cancel := context.WithTimeout(ctx, timeout+waitGrace)
		r, err := get[waitResult](c, tctx, "wait", waitArgs{After: after, Rev: rev, TimeoutMS: max(timeout.Milliseconds(), 1)})
		cancel()
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if errors.Is(err, errUnreachable) || errors.Is(err, context.DeadlineExceeded) {
			if lostAt.IsZero() {
				lostAt = time.Now()
			}
			if time.Since(lostAt) < c.patience() {
				select {
				case <-ctx.Done():
				case <-time.After(pause):
				}
				pause = min(2*pause, 5*time.Second)
				continue
			}
		}
		if err != nil {
			return 0, err
		}
		if !r.Timeout {
			return r.Cursor, nil
		}
		lostAt, pause = time.Time{}, 250*time.Millisecond
	}
}

func (c *Client) Edit(ctx context.Context, actor string, id int64, text string, ifRevision int64) (bus.Message, error) {
	return get[bus.Message](c, ctx, "edit", editArgs{Actor: actor, ID: id, Text: text, IfRevision: ifRevision})
}

func (c *Client) Delete(ctx context.Context, actor string, id int64) (bus.Message, error) {
	return get[bus.Message](c, ctx, "delete", actorID{Actor: actor, ID: id})
}

func (c *Client) React(ctx context.Context, actor string, id int64, emoji string, remove bool) (bus.Message, error) {
	return get[bus.Message](c, ctx, "react", reactArgs{Actor: actor, ID: id, Emoji: emoji, Remove: remove})
}

func (c *Client) Typing(ctx context.Context, actor, channel string, thread int64) error {
	return c.call(ctx, "typing", channelArgs{Actor: actor, Path: channel, Thread: thread}, nil)
}

func (c *Client) Typers(ctx context.Context) ([]bus.Typer, error) {
	return get[[]bus.Typer](c, ctx, "typers", struct{}{})
}

func (c *Client) Label(ctx context.Context, actor string, id int64, label string, on bool) (bus.Message, error) {
	return get[bus.Message](c, ctx, "label", labelArgs{Actor: actor, ID: id, Label: label, On: on})
}

func (c *Client) Changes(ctx context.Context, after int64, limit int) ([]bus.Change, error) {
	return get[[]bus.Change](c, ctx, "changes", cursorArgs{After: after, Limit: limit})
}

func (c *Client) Schedule(ctx context.Context, in bus.ScheduleInput) (bus.Schedule, error) {
	return get[bus.Schedule](c, ctx, "schedule", in)
}

func (c *Client) Schedules(ctx context.Context, f bus.ScheduleFilter) ([]bus.Schedule, error) {
	return get[[]bus.Schedule](c, ctx, "schedules", f)
}

func (c *Client) CancelSchedule(ctx context.Context, actor string, id int64) (bus.Schedule, error) {
	return get[bus.Schedule](c, ctx, "cancel_schedule", actorID{Actor: actor, ID: id})
}

func (c *Client) SendDue(ctx context.Context, now time.Time) (int, error) {
	return get[int](c, ctx, "send_due", timeArgs{Now: now})
}

func (c *Client) LinkSlack(ctx context.Context, l bus.SlackLink) error {
	return c.call(ctx, "link_slack", l, nil)
}

func (c *Client) SlackLinkByTS(ctx context.Context, channel, ts string) (bus.SlackLink, error) {
	return get[bus.SlackLink](c, ctx, "slack_link_by_ts", slackArgs{Channel: channel, TS: ts})
}

func (c *Client) SlackLinkByMessage(ctx context.Context, id int64) (bus.SlackLink, error) {
	return get[bus.SlackLink](c, ctx, "slack_link_by_message", slackArgs{ID: id})
}

func (c *Client) SlackCursor(ctx context.Context) (int64, error) {
	return get[int64](c, ctx, "slack_cursor", struct{}{})
}

func (c *Client) SetSlackCursor(ctx context.Context, seq int64) error {
	return c.call(ctx, "set_slack_cursor", slackArgs{Seq: seq}, nil)
}

func (c *Client) PutLink(ctx context.Context, l bus.Link) error {
	return c.call(ctx, "put_link", l, nil)
}

func (c *Client) LinkByKey(ctx context.Context, system, key string) (bus.Link, error) {
	return get[bus.Link](c, ctx, "link_by_key", linkArgs{System: system, Key: key})
}

func (c *Client) LinkByMessage(ctx context.Context, system string, message int64) (bus.Link, error) {
	return get[bus.Link](c, ctx, "link_by_message", linkArgs{System: system, Message: message})
}

func (c *Client) SyncCursor(ctx context.Context, system, name string) (string, error) {
	return get[string](c, ctx, "sync_cursor", linkArgs{System: system, Name: name})
}

func (c *Client) SetSyncCursor(ctx context.Context, system, name, value string) error {
	return c.call(ctx, "set_sync_cursor", linkArgs{System: system, Name: name, Value: value}, nil)
}

func (c *Client) CachedUnfurl(ctx context.Context, url string) (bus.Unfurl, error) {
	return get[bus.Unfurl](c, ctx, "cached_unfurl", urlArgs{URL: url})
}

func (c *Client) SaveUnfurl(ctx context.Context, u bus.Unfurl) error {
	return c.call(ctx, "save_unfurl", u, nil)
}

func (c *Client) HideUnfurls(ctx context.Context, actor string, id int64) error {
	return c.call(ctx, "hide_unfurls", actorID{Actor: actor, ID: id}, nil)
}

func (c *Client) HiddenUnfurls(ctx context.Context, ids []int64) (map[int64]bool, error) {
	return get[map[int64]bool](c, ctx, "hidden_unfurls", actorIDs{IDs: ids})
}

func (c *Client) SetPresence(ctx context.Context, actor string, ttl time.Duration) error {
	return c.call(ctx, "set_presence", presenceArgs{Actor: actor, TTL: ttl}, nil)
}

func (c *Client) Live(ctx context.Context, actor string) (bool, error) {
	return get[bool](c, ctx, "live", presenceArgs{Actor: actor})
}

func (c *Client) Beat(ctx context.Context, run string, at time.Time) error {
	return c.call(ctx, "beat", beatArgs{Run: run, At: at}, nil)
}

func (c *Client) LastBeat(ctx context.Context, run string) (time.Time, bool, error) {
	r, err := get[beatResult](c, ctx, "last_beat", beatArgs{Run: run})
	return r.At, r.OK, err
}

func (c *Client) SaveBlob(ctx context.Context, data []byte) (string, error) {
	sha := blob.Sum(data)
	return sha, c.Put(ctx, sha, data)
}

// Put uploads a blob and keeps a copy in the local cache.
func (c *Client) Put(ctx context.Context, sha string, data []byte) error {
	if err := c.putBlob(ctx, sha, data); err != nil {
		return err
	}
	return c.Cache.Put(ctx, sha, data)
}

// Path is the local cache file for a blob, downloaded once.
func (c *Client) Path(ctx context.Context, sha string) (string, error) {
	if p, err := c.Cache.Path(ctx, sha); err == nil {
		return p, nil
	}
	if !blob.ValidSHA(sha) {
		return "", fmt.Errorf("%w: blob %q is not a SHA-256", bus.ErrInvalid, sha)
	}
	resp, err := c.blob(ctx, http.MethodGet, sha, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, bus.MaxAttachmentSize+1))
	if err != nil {
		return "", err
	}
	if err := c.Cache.Put(ctx, sha, data); err != nil {
		return "", err
	}
	return c.Cache.Path(ctx, sha)
}

func (c *Client) BlobPath(sha string) string {
	p, _ := c.Path(context.Background(), sha)
	return p
}

func (c *Client) Attachment(ctx context.Context, ref string) (bus.Attachment, string, error) {
	a, err := get[bus.Attachment](c, ctx, "attachment", refArgs{Ref: ref})
	if err != nil {
		return a, "", err
	}
	path, err := c.Path(ctx, a.SHA256)
	return a, path, err
}
