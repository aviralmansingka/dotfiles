package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
)

const doctorHelp = `Check a bus end to end:
  mission doctor [--agent NAME [--wait 120s]] [--json]
      Checks the bus MISSION_BUS names (file, postgres:// or https://): it
      answers, the token is accepted, who you act as, a post read back, a
      long-poll woken by a post, and an attachment round trip with its hash
      checked. --agent posts an @mention of NAME and waits for its reply in
      the thread, which proves dispatch and an agent turn. Probes go to the
      private channel mission-doctor and are deleted afterwards. Prints one
      line per check and exits 1 on any failure.
`

const doctorChannel = "mission-doctor"

type doctorCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type doctorRun struct {
	store     missionBus
	actor     string
	agent     string
	agentWait time.Duration
	pollBound time.Duration
	nonce     string
	w         io.Writer
	checks    []doctorCheck
	posted    []bus.Message
}

func cmdDoctor(a Args, parseErr error) int {
	if parseErr != nil {
		return emit(nil, parseErr)
	}
	if a.Has("help") {
		fmt.Print(doctorHelp)
		return 0
	}
	for k := range a.Flags {
		if k != "agent" && k != "wait" && k != "as" && k != "json" {
			return emit(nil, mission.Problem("usage", "doctor does not take --%s", k))
		}
	}
	if len(a.Pos) != 1 {
		return emit(nil, mission.Problem("usage", "doctor takes no arguments"))
	}
	wait := 120 * time.Second
	if a.Has("wait") {
		d, err := positiveDuration(a, "wait")
		if err != nil {
			return emit(nil, err)
		}
		wait = d
	}
	if a.Has("wait") && !a.Has("agent") {
		return emit(nil, mission.Problem("usage", "--wait goes with --agent NAME"))
	}
	actor, err := busActor(busProfile(a))
	if err != nil {
		return emit(nil, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var w io.Writer = os.Stdout
	if a.Has("json") {
		w = io.Discard
	}
	checks := runDoctor(ctx, w, actor, a.Get("agent"), wait)
	failed := 0
	for _, c := range checks {
		if !c.OK {
			failed++
		}
	}
	if a.Has("json") {
		var e error
		if failed > 0 {
			e = mission.Problem("doctor_failed", "%d of %d checks failed", failed, len(checks))
		}
		emitTo(os.Stdout, busResponse{"checks": checks}, e, false)
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func runDoctor(ctx context.Context, w io.Writer, actor, agent string, agentWait time.Duration) []doctorCheck {
	d := &doctorRun{actor: actor, agent: agent, agentWait: agentWait, pollBound: 10 * time.Second, nonce: doctorNonce(), w: w}
	d.run(ctx)
	return d.checks
}

func doctorNonce() string {
	raw := make([]byte, 4)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

func (d *doctorRun) report(name string, err error, detail string, args ...any) bool {
	c := doctorCheck{Name: name, OK: err == nil, Detail: fmt.Sprintf(detail, args...)}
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

func (d *doctorRun) run(ctx context.Context) {
	loc, err := sqlitebus.DefaultPath()
	if err != nil {
		d.report("bus", err, "")
		return
	}
	where := doctorWhere(loc)
	if httpbus.IsURL(loc) {
		if !d.remote(ctx, loc, where) {
			return
		}
	} else {
		store, err := openBus(ctx)
		if err != nil {
			d.report("bus", fmt.Errorf("%s: %w", where, err), "")
			return
		}
		d.store = store
		head, err := store.Head(ctx)
		if !d.report("bus", wrap(where, err), "%s answers (head #%d)", where, head) {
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

func doctorWhere(loc string) string {
	switch {
	case httpbus.IsURL(loc):
		return loc
	case pgbus.IsURL(loc):
		u, err := url.Parse(loc)
		if err != nil {
			return "postgres bus"
		}
		return "postgres://" + u.Host + u.Path
	}
	return "file bus " + loc
}

func (d *doctorRun) remote(ctx context.Context, loc, where string) bool {
	c, err := httpbus.Dial(loc, nil)
	if err != nil {
		d.report("bus", err, "")
		return false
	}
	c.Cache = blobstore.Dir(scratchDir("mission-doctor-cache"))
	d.store = c
	if !d.report("bus", wrap(where, c.Health(ctx)), "%s answers /healthz", where) {
		return false
	}
	p, err := c.Whoami(ctx)
	if errors.Is(err, httpbus.ErrUnauthorized) {
		err = fmt.Errorf("the server refused the token: check MISSION_BUS_TOKEN or %s", httpbus.RemoteEnvPath())
	}
	if !d.report("token", err, "accepted for principal %s", p) {
		return false
	}
	if !httpbus.Allowed(p, d.actor) {
		d.report("identity", fmt.Errorf("acting as %s, but the token is for %s; set USER or --as to match", d.actor, p), "")
		return false
	}
	d.report("identity", nil, "acting as %s with a token for %s", d.actor, p)
	return true
}

func scratchDir(name string) string {
	dir, err := os.MkdirTemp("", name+"-*")
	if err != nil {
		return os.TempDir()
	}
	return dir
}

func (d *doctorRun) post(ctx context.Context, in bus.PostInput) (bus.Message, error) {
	in.Channel, in.Private, in.Author = doctorChannel, true, d.actor
	r, err := d.store.Post(ctx, in)
	if err == nil {
		d.posted = append(d.posted, r.Message)
	}
	return r.Message, err
}

func (d *doctorRun) roundTrip(ctx context.Context) bool {
	start := time.Now()
	text := "mission doctor probe " + d.nonce
	m, err := d.post(ctx, bus.PostInput{Text: text, IdempotencyKey: "doctor-" + d.nonce})
	if err != nil {
		return d.report("post", err, "")
	}
	got, err := d.store.Read(ctx, bus.ReadFilter{Channel: doctorChannel, After: m.ID - 1, Limit: 1})
	if err == nil && (len(got) != 1 || got[0].ID != m.ID || got[0].Text != text) {
		err = fmt.Errorf("posted #%d to %s but read back %d messages", m.ID, doctorChannel, len(got))
	}
	return d.report("post", err, "posted #%d to %s and read it back in %s", m.ID, doctorChannel, since(start))
}

func since(t time.Time) time.Duration { return time.Since(t).Round(time.Millisecond) }

func (d *doctorRun) longPoll(ctx context.Context) {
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

func (d *doctorRun) attachment(ctx context.Context) {
	data := make([]byte, 4096)
	rand.Read(data)
	sha := blob.Sum(data)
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
	if err == nil && (a.SHA256 != sha || blob.Sum(got) != sha || !bytes.Equal(got, data)) {
		err = fmt.Errorf("downloaded %d bytes hashing to %s, want %s", len(got), blob.Sum(got), sha)
	}
	if err != nil {
		d.report("attachment", err, "")
		return
	}
	route, err := d.blobRoute(ctx, sha)
	d.report("attachment", err, "%d bytes up and back, sha256 matches, %s", len(data), route)
}

func (d *doctorRun) blobRoute(ctx context.Context, sha string) (string, error) {
	if c, ok := d.store.(*httpbus.Client); ok {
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
	if b, ok := d.store.(httpbus.Bucket); ok && b.Stored() {
		return "stored in the bucket", nil
	}
	return "stored in the bus", nil
}

func (d *doctorRun) agentActor() string {
	if strings.Contains(d.agent, "/") {
		return d.agent
	}
	user, _, _ := strings.Cut(d.actor, "/")
	return user + "/" + strings.TrimPrefix(d.agent, "@")
}

func (d *doctorRun) mention(ctx context.Context) {
	agent := d.agentActor()
	name := "agent"
	actors, err := d.store.Actors(ctx)
	if err != nil {
		d.report(name, err, "")
		return
	}
	text := fmt.Sprintf("@%s mission doctor: reply in this thread with anything. (%s)", agent, d.nonce)
	mentions, err := bus.ResolveMentions(d.actor, text, actors)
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

func (d *doctorRun) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var errs []string
	for i := len(d.posted) - 1; i >= 0; i-- {
		m := d.posted[i]
		if _, err := d.store.Delete(ctx, m.Author, m.ID); err != nil {
			errs = append(errs, fmt.Sprintf("#%d: %v", m.ID, err))
		}
	}
	if c, ok := d.store.(*httpbus.Client); ok {
		dir, _ := c.Cache.(blobstore.Dir)
		os.RemoveAll(string(dir))
	}
	if len(d.posted) == 0 {
		return
	}
	var err error
	if len(errs) > 0 {
		err = fmt.Errorf("could not delete %s", strings.Join(errs, "; "))
	}
	d.report("cleanup", err, "deleted %d probe messages from %s", len(d.posted), doctorChannel)
}
