package doctor

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

const Channel = "mission-doctor"

type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type probe struct {
	store     Bus
	actor     string
	agent     string
	agentWait time.Duration
	pollBound time.Duration
	nonce     string
	w         io.Writer
	checks    []Check
	posted    []bus.Message
}

type Bus interface {
	bus.Store
	Attachment(ctx context.Context, ref string) (bus.Attachment, string, error)
}

type Remote interface {
	Bus
	Health(ctx context.Context) error
	Whoami(ctx context.Context) (string, error)
	Allowed(principal, actor string) bool
}

type Target struct {
	Where string
	Open  func(ctx context.Context) (Bus, error)
	Dial  func() (Remote, error)
}

func Run(ctx context.Context, w io.Writer, locate func() (Target, error), actor, agent string, agentWait time.Duration) []Check {
	d := &probe{actor: actor, agent: agent, agentWait: agentWait, pollBound: 10 * time.Second, nonce: nonce(), w: w}
	d.run(ctx, locate)
	return d.checks
}

func nonce() string {
	raw := make([]byte, 4)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

func (d *probe) report(name string, err error, detail string, args ...any) bool {
	c := Check{Name: name, OK: err == nil, Detail: fmt.Sprintf(detail, args...)}
	if err != nil {
		c.Detail = err.Error()
	}
	d.checks = append(d.checks, c)
	status := "ok"
	if !c.OK {
		status = "FAIL"
	}
	fmt.Fprintf(d.w, "%-4s  %-10s  %s\n", status, name, c.Detail)
	return c.OK
}

func (d *probe) run(ctx context.Context, locate func() (Target, error)) {
	t, err := locate()
	if err != nil {
		d.report("bus", err, "")
		return
	}
	if t.Dial != nil {
		if !d.remote(ctx, t) {
			return
		}
	} else {
		store, err := t.Open(ctx)
		if err != nil {
			d.report("bus", fmt.Errorf("%s: %w", t.Where, err), "")
			return
		}
		d.store = store
		head, err := store.Head(ctx)
		if !d.report("bus", wrap(t.Where, err), "%s answers (head #%d)", t.Where, head) {
			store.Close()
			return
		}
		d.report("identity", nil, "acting as %s on a direct store (no token)", d.actor)
	}
	defer d.store.Close()
	defer d.cleanup()
	if !d.roundTrip(ctx) {
		return
	}
	d.longPoll(ctx)
	d.attachment(ctx)
	if d.agent != "" {
		d.mention(ctx)
	}
}

func wrap(where string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", where, err)
}

func (d *probe) remote(ctx context.Context, t Target) bool {
	c, err := t.Dial()
	if err != nil {
		d.report("bus", err, "")
		return false
	}
	d.store = c
	if !d.report("bus", wrap(t.Where, c.Health(ctx)), "%s answers /healthz", t.Where) {
		return false
	}
	p, err := c.Whoami(ctx)
	if !d.report("token", err, "accepted for principal %s", p) {
		return false
	}
	if !c.Allowed(p, d.actor) {
		d.report("identity", fmt.Errorf("acting as %s, but the token is for %s; set MISSION_USER (or USER) or --as to match", d.actor, p), "")
		return false
	}
	d.report("identity", nil, "acting as %s with a token for %s", d.actor, p)
	return true
}

func (d *probe) post(ctx context.Context, in bus.PostInput) (bus.Message, error) {
	in.Channel, in.Private, in.Author = Channel, true, d.actor
	r, err := d.store.Post(ctx, in)
	if err == nil {
		d.posted = append(d.posted, r.Message)
	}
	return r.Message, err
}

func (d *probe) roundTrip(ctx context.Context) bool {
	start := time.Now()
	text := "mission doctor probe " + d.nonce
	m, err := d.post(ctx, bus.PostInput{Text: text, IdempotencyKey: "doctor-" + d.nonce})
	if err != nil {
		return d.report("post", err, "")
	}
	got, err := d.store.Read(ctx, bus.ReadFilter{Channel: Channel, After: m.ID - 1, Limit: 1})
	if err == nil && (len(got) != 1 || got[0].ID != m.ID || got[0].Text != text) {
		err = fmt.Errorf("posted #%d to %s but read back %d messages", m.ID, Channel, len(got))
	}
	return d.report("post", err, "posted #%d to %s and read it back in %s", m.ID, Channel, since(start))
}

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func since(t time.Time) time.Duration { return time.Since(t).Round(time.Millisecond) }

func (d *probe) longPoll(ctx context.Context) {
	head, err := d.store.Head(ctx)
	if err != nil {
		d.report("long-poll", err, "")
		return
	}
	wctx, cancel := context.WithTimeout(ctx, d.pollBound)
	defer cancel()
	type woke struct {
		cursor int64
		at     time.Time
		err    error
	}
	done := make(chan woke, 1)
	go func() {
		cur, err := d.store.Wait(wctx, head)
		done <- woke{cur, time.Now(), err}
	}()
	time.Sleep(200 * time.Millisecond)
	posted := time.Now()
	if _, err := d.post(ctx, bus.PostInput{Text: "mission doctor wake " + d.nonce}); err != nil {
		cancel()
		<-done
		d.report("long-poll", err, "")
		return
	}
	r := <-done
	if r.err != nil {
		if errors.Is(r.err, context.DeadlineExceeded) {
			r.err = fmt.Errorf("a wait after #%d did not return within %s of a post", head, d.pollBound)
		}
		d.report("long-poll", r.err, "")
		return
	}
	lag := max(r.at.Sub(posted), 0).Round(time.Millisecond)
	d.report("long-poll", nil, "a wait after #%d returned #%d %s after a post (bound %s)", head, r.cursor, lag, d.pollBound)
}

func (d *probe) attachment(ctx context.Context) {
	data := make([]byte, 4096)
	rand.Read(data)
	sha := sum(data)
	m, err := d.post(ctx, bus.PostInput{Text: "mission doctor attachment " + d.nonce,
		Attachments: []bus.AttachmentInput{{Name: "doctor-" + d.nonce + ".bin", ContentType: "application/octet-stream", Data: data}}})
	if err == nil && (len(m.Attachments) != 1 || m.Attachments[0].SHA256 != sha) {
		err = fmt.Errorf("the bus recorded %+v for a file with sha256 %s", m.Attachments, sha)
	}
	if err != nil {
		d.report("attachment", err, "")
		return
	}
	a, path, err := d.store.Attachment(ctx, strconv.FormatInt(m.Attachments[0].ID, 10))
	if err != nil {
		d.report("attachment", err, "")
		return
	}
	got, err := os.ReadFile(path)
	if err == nil && (a.SHA256 != sha || sum(got) != sha || !bytes.Equal(got, data)) {
		err = fmt.Errorf("downloaded %d bytes hashing to %s, want %s", len(got), sum(got), sha)
	}
	if err != nil {
		d.report("attachment", err, "")
		return
	}
	route, err := d.blobRoute(ctx, sha)
	d.report("attachment", err, "%d bytes up and back, sha256 matches, %s", len(data), route)
}

func (d *probe) blobRoute(ctx context.Context, sha string) (string, error) {
	if c, ok := d.store.(interface {
		PresignedURL(ctx context.Context, method, sha string) (string, error)
	}); ok {
		u, err := c.PresignedURL(ctx, "GET", sha)
		if err != nil || u == "" {
			return "through the bus server", err
		}
		host := u
		if p, err := url.Parse(u); err == nil {
			host = p.Host
		}
		return "through presigned URLs at " + host, nil
	}
	if b, ok := d.store.(interface{ Stored() bool }); ok && b.Stored() {
		return "stored in the bucket", nil
	}
	return "stored in the bus", nil
}

func (d *probe) agentActor() string {
	if strings.Contains(d.agent, "/") {
		return d.agent
	}
	user, _, _ := strings.Cut(d.actor, "/")
	return user + "/" + strings.TrimPrefix(d.agent, "@")
}

func (d *probe) mention(ctx context.Context) {
	agent := d.agentActor()
	name := "agent"
	actors, err := d.store.Actors(ctx)
	if err != nil {
		d.report(name, err, "")
		return
	}
	text := fmt.Sprintf("@%s mission doctor: reply in this thread with anything. (%s)", agent, d.nonce)
	mentions, err := bus.ResolveMentions("", d.actor, text, actors)
	if err != nil {
		d.report(name, fmt.Errorf("%w; the agent must have posted or run actors register first", err), "")
		return
	}
	cursor, err := d.store.Head(ctx)
	if err != nil {
		d.report(name, err, "")
		return
	}
	start := time.Now()
	root, err := d.post(ctx, bus.PostInput{Text: text, Mentions: mentions})
	if err != nil {
		d.report(name, err, "")
		return
	}
	wctx, cancel := context.WithTimeout(ctx, d.agentWait)
	defer cancel()
	for {
		replies, err := d.store.Read(wctx, bus.ReadFilter{Thread: root.ID, Author: agent, Limit: 1})
		if err == nil && len(replies) > 0 {
			d.posted = append(d.posted, replies[0])
			d.report(name, nil, "%s replied as #%d in %s", agent, replies[0].ID, since(start))
			return
		}
		if err == nil {
			cursor, err = d.store.Wait(wctx, cursor)
		}
		if err != nil {
			if wctx.Err() != nil && ctx.Err() == nil {
				err = fmt.Errorf("no reply from %s to #%d within %s; is dispatch running for this bus?", agent, root.ID, d.agentWait)
			}
			d.report(name, err, "")
			return
		}
	}
}

func (d *probe) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var errs []string
	for i := len(d.posted) - 1; i >= 0; i-- {
		m := d.posted[i]
		if _, err := d.store.Delete(ctx, m.Author, m.ID); err != nil {
			errs = append(errs, fmt.Sprintf("#%d: %v", m.ID, err))
		}
	}
	if len(d.posted) == 0 {
		return
	}
	var err error
	if len(errs) > 0 {
		err = fmt.Errorf("could not delete %s", strings.Join(errs, "; "))
	}
	d.report("cleanup", err, "deleted %d probe messages from %s", len(d.posted), Channel)
}
