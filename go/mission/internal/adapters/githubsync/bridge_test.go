package githubsync

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

const repo = "acme/app"

type created struct {
	Number int
	Body   string
}

type fakeAPI struct {
	issues   []Issue
	comments map[int][]Comment
	pulls    map[int]Pull
	reviews  map[int][]Review
	notes    map[int][]ReviewComment
	checks   map[string][]CheckRun
	created  []created
	since    []time.Time
	clock    time.Time
}

func newFake() *fakeAPI {
	return &fakeAPI{comments: map[int][]Comment{}, pulls: map[int]Pull{}, reviews: map[int][]Review{}, notes: map[int][]ReviewComment{},
		checks: map[string][]CheckRun{}, clock: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
}

func (f *fakeAPI) touch(number int) {
	f.clock = f.clock.Add(time.Minute)
	for i := range f.issues {
		if f.issues[i].Number == number {
			f.issues[i].UpdatedAt = f.clock
		}
	}
}

func (f *fakeAPI) Issues(_ context.Context, _ string, since time.Time) ([]Issue, error) {
	f.since = append(f.since, since)
	var out []Issue
	for _, is := range f.issues {
		if !is.UpdatedAt.Before(since) {
			out = append(out, is)
		}
	}
	return out, nil
}

func (f *fakeAPI) Comments(_ context.Context, _ string, n int) ([]Comment, error) {
	return f.comments[n], nil
}
func (f *fakeAPI) Pull(_ context.Context, _ string, n int) (Pull, error) { return f.pulls[n], nil }
func (f *fakeAPI) Reviews(_ context.Context, _ string, n int) ([]Review, error) {
	return f.reviews[n], nil
}
func (f *fakeAPI) ReviewComments(_ context.Context, _ string, n int) ([]ReviewComment, error) {
	return f.notes[n], nil
}
func (f *fakeAPI) CheckRuns(_ context.Context, _ string, sha string) ([]CheckRun, error) {
	return f.checks[sha], nil
}

func (f *fakeAPI) OpenPulls(_ context.Context, _ string) ([]Pull, error) {
	var out []Pull
	for _, is := range f.issues {
		if is.PullRequest != nil && is.State == "open" {
			out = append(out, f.pulls[is.Number])
		}
	}
	return out, nil
}

func (f *fakeAPI) CreateComment(_ context.Context, _ string, n int, body string) (Comment, error) {
	f.created = append(f.created, created{n, body})
	c := Comment{ID: int64(9000 + len(f.created)), Body: body, User: User{"aviral-gh"}}
	f.comments[n] = append(f.comments[n], c)
	f.touch(n)
	return c, nil
}

type harness struct {
	t      *testing.T
	ctx    context.Context
	store  *sqlitebus.Store
	api    *fakeAPI
	bridge *Bridge
}

func newHarness(t *testing.T, outbound bool) *harness {
	t.Helper()
	ctx := context.Background()
	store, err := sqlitebus.Open(ctx, filepath.Join(t.TempDir(), "bus.db"), blobstore.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	api := newFake()
	cfg := Config{Interval: time.Minute, Backfill: 24 * time.Hour, Repos: []Repo{{Repo: repo, Channel: "github/app", Outbound: outbound}},
		Users: map[string]string{"aviral-gh": "aviral"}}
	h := &harness{t: t, ctx: ctx, store: store, api: api}
	h.bridge = &Bridge{Store: store, Links: store, API: api, Config: cfg, Now: func() time.Time { return api.clock }}
	return h
}

func (h *harness) once() {
	h.t.Helper()
	if err := h.bridge.Once(h.ctx); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) read(f bus.ReadFilter) []bus.Message {
	h.t.Helper()
	ms, err := h.store.Read(h.ctx, f)
	if err != nil {
		h.t.Fatal(err)
	}
	return ms
}

func (h *harness) root(t *testing.T) bus.Message {
	t.Helper()
	ms := h.read(bus.ReadFilter{Channel: "github/app"})
	for _, m := range ms {
		if m.Re == 0 {
			return m
		}
	}
	t.Fatalf("no root in %+v", ms)
	return bus.Message{}
}

func (h *harness) replies(t *testing.T) []bus.Message {
	t.Helper()
	root := h.root(t)
	return slices.DeleteFunc(h.read(bus.ReadFilter{Thread: root.ID}), func(m bus.Message) bool { return m.ID == root.ID })
}

func (h *harness) pr(number int, sha string) {
	h.api.clock = h.api.clock.Add(time.Minute)
	h.api.issues = append(h.api.issues, Issue{Number: number, Title: "Fix login", Body: "cc @aviral-gh and @stranger", State: "open",
		HTMLURL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, number), User: User{"octocat"}, Labels: []Label{{"bug"}, {"good first issue"}},
		Assignees: []User{{"octocat"}}, PullRequest: &struct{}{}, UpdatedAt: h.api.clock})
	p := Pull{Number: number}
	p.Head.SHA = sha
	h.api.pulls[number] = p
}

func TestPullRequestBecomesThreadWithLabels(t *testing.T) {
	h := newHarness(t, false)
	h.pr(12, "abc1234def")
	h.api.comments[12] = []Comment{{ID: 1, Body: "looks good", User: User{"hubot"}}}
	h.api.reviews[12] = []Review{{ID: 2, State: "CHANGES_REQUESTED", Body: "fix tests", User: User{"hubot"}}, {ID: 3, State: "APPROVED", User: User{"hubot"}}, {ID: 4, State: "COMMENTED", User: User{"hubot"}}}
	h.api.notes[12] = []ReviewComment{{ID: 5, Path: "app/login.go", Line: 42, Body: "nit: rename", User: User{"hubot"}}}
	h.once()
	root := h.root(t)
	if !strings.HasPrefix(root.Text, "PR #12: Fix login\nhttps://github.com/acme/app/pull/12") || !strings.Contains(root.Text, "cc @aviral and `@stranger`") {
		t.Fatalf("root text %q", root.Text)
	}
	if root.Author != "github.octocat" {
		t.Fatalf("root author %s", root.Author)
	}
	want := map[string]string{"state": "open", "review": "approved", "head": "abc1234def", "tag.bug": "", "tag.good-first-issue": "", "assignee.octocat": ""}
	for k, v := range want {
		if got, ok := root.Labels[k]; !ok || got != v {
			t.Fatalf("label %s = %q, %v; labels %v", k, got, ok, root.Labels)
		}
	}
	var texts []string
	for _, m := range h.replies(t) {
		texts = append(texts, m.Author+": "+m.Text)
	}
	wantTexts := []string{"github.hubot: looks good", "github.hubot: requested changes: fix tests", "github.hubot: approved", "github.hubot: `app/login.go:42` nit: rename"}
	if !slices.Equal(texts, wantTexts) {
		t.Fatalf("replies %q", texts)
	}
}

func TestResyncIsIdempotent(t *testing.T) {
	h := newHarness(t, false)
	h.pr(12, "abc")
	h.api.comments[12] = []Comment{{ID: 1, Body: "first", User: User{"hubot"}}}
	h.once()
	rev, _ := h.store.Rev(h.ctx)
	if err := h.store.SetSyncCursor(h.ctx, System, "since:"+repo, "2000-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	h.once()
	h.once()
	if again, _ := h.store.Rev(h.ctx); again != rev {
		t.Fatalf("re-sync changed the bus: rev %d -> %d", rev, again)
	}
	if n := len(h.read(bus.ReadFilter{})); n != 2 {
		t.Fatalf("%d messages after re-sync", n)
	}
}

func TestCursorResumesAfterRestart(t *testing.T) {
	h := newHarness(t, false)
	h.pr(12, "abc")
	h.once()
	updated := h.api.issues[0].UpdatedAt
	h.bridge = &Bridge{Store: h.store, Links: h.store, API: h.api, Config: h.bridge.Config, Now: func() time.Time { return updated.Add(time.Hour) }}
	h.api.comments[12] = []Comment{{ID: 1, Body: "while down", User: User{"hubot"}}}
	h.api.touch(12)
	h.once()
	if got := h.api.since[len(h.api.since)-1]; !got.Equal(updated) {
		t.Fatalf("resumed since %v, want %v", got, updated)
	}
	if rs := h.replies(t); len(rs) != 1 || rs[0].Text != "while down" {
		t.Fatalf("replies %+v", rs)
	}
}

func TestEditsUpdateAndDeletesTombstone(t *testing.T) {
	h := newHarness(t, false)
	h.pr(12, "abc")
	h.api.comments[12] = []Comment{{ID: 1, Body: "typo", User: User{"hubot"}}, {ID: 2, Body: "gone soon", User: User{"hubot"}}}
	h.once()
	h.api.comments[12] = []Comment{{ID: 1, Body: "fixed", User: User{"hubot"}}}
	h.api.issues[0].Title = "Fix login flow"
	h.api.touch(12)
	h.once()
	if root := h.root(t); !strings.HasPrefix(root.Text, "PR #12: Fix login flow") || root.EditedAt == nil {
		t.Fatalf("root not edited: %+v", root)
	}
	rs := h.replies(t)
	if len(rs) != 2 || rs[0].Text != "fixed" || rs[0].EditedAt == nil || rs[1].DeletedAt == nil {
		t.Fatalf("replies %+v", rs)
	}
}

func TestStateLabelsFollowCloseAndMerge(t *testing.T) {
	h := newHarness(t, false)
	h.pr(12, "abc")
	h.once()
	h.api.issues[0].State = "closed"
	p := h.api.pulls[12]
	p.Merged = true
	h.api.pulls[12] = p
	h.api.issues[0].Labels = nil
	h.api.touch(12)
	h.once()
	root := h.root(t)
	if root.Labels["state"] != "merged" {
		t.Fatalf("labels %v", root.Labels)
	}
	if _, ok := root.Labels["tag.bug"]; ok {
		t.Fatalf("removed GitHub label stayed: %v", root.Labels)
	}
}

func TestCILabelsTransitionAndFailureReplyOnce(t *testing.T) {
	h := newHarness(t, false)
	h.pr(12, "abc1234def")
	h.api.checks["abc1234def"] = []CheckRun{{ID: 70, Name: "Build / test", Status: "in_progress"}}
	h.once()
	if got := h.root(t).Labels["ci.Build-test"]; got != "pending" {
		t.Fatalf("ci label %q", got)
	}
	h.api.checks["abc1234def"] = []CheckRun{{ID: 70, Name: "Build / test", Status: "completed", Conclusion: "failure", HTMLURL: "https://ci/70"}}
	h.once()
	h.once()
	if got := h.root(t).Labels["ci.Build-test"]; got != "failure" {
		t.Fatalf("ci label %q", got)
	}
	rs := h.replies(t)
	if len(rs) != 1 || rs[0].Author != Bot || rs[0].Text != "CI failed: Build / test on abc1234\nhttps://ci/70" {
		t.Fatalf("replies %+v", rs)
	}
	h.api.checks["abc1234def"] = []CheckRun{{ID: 71, Name: "Build / test", Status: "completed", Conclusion: "success"}}
	h.once()
	if got := h.root(t).Labels["ci.Build-test"]; got != "success" {
		t.Fatalf("ci label %q", got)
	}
	p := h.api.pulls[12]
	p.Head.SHA = "fff0000"
	h.api.pulls[12] = p
	h.api.checks["fff0000"] = []CheckRun{{ID: 72, Name: "lint", Status: "completed", Conclusion: "failure"}}
	h.once()
	labels := h.root(t).Labels
	if _, stale := labels["ci.Build-test"]; stale || labels["ci.lint"] != "failure" {
		t.Fatalf("labels after push %v", labels)
	}
	if n := len(h.replies(t)); n != 2 {
		t.Fatalf("%d replies, want a second failure reply", n)
	}
}

func TestOutboundReplyBecomesCommentWithoutEcho(t *testing.T) {
	h := newHarness(t, true)
	h.pr(12, "abc")
	h.once()
	root := h.root(t)
	for _, in := range []bus.PostInput{
		{Channel: "github/app", Re: root.ID, Author: "aviral", Text: "on it"},
		{Channel: "github/app", Re: root.ID, Author: "aviral/captain-x", Text: "agent note"},
		{Channel: "github/app", Author: "aviral", Text: "unrelated root"},
	} {
		if _, err := h.store.Post(h.ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	h.once()
	h.once()
	if len(h.api.created) != 1 || h.api.created[0] != (created{12, "**aviral** (mission): on it"}) {
		t.Fatalf("created %+v", h.api.created)
	}
	if n := len(h.replies(t)); n != 2 {
		t.Fatalf("%d replies; the comment echoed back", n)
	}
}

func TestOutboundIsOffByDefault(t *testing.T) {
	h := newHarness(t, false)
	h.pr(12, "abc")
	h.once()
	if _, err := h.store.Post(h.ctx, bus.PostInput{Channel: "github/app", Re: h.root(t).ID, Author: "aviral", Text: "on it"}); err != nil {
		t.Fatal(err)
	}
	h.once()
	if len(h.api.created) != 0 {
		t.Fatalf("created %+v", h.api.created)
	}
}

func TestClientRevalidatesWithETagAndFollowsPages(t *testing.T) {
	var conditional int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("page") == "2" {
			w.Header().Set("ETag", `"p2"`)
			if r.Header.Get("If-None-Match") == `"p2"` {
				conditional++
				w.WriteHeader(http.StatusNotModified)
				return
			}
			fmt.Fprint(w, `[{"id":2,"body":"b"}]`)
			return
		}
		w.Header().Set("ETag", `"p1"`)
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=2>; rel="next"`, "http://"+r.Host, r.URL.Path))
		if r.Header.Get("If-None-Match") == `"p1"` {
			conditional++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		fmt.Fprint(w, `[{"id":1,"body":"a"}]`)
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL, Token: "tok", HTTP: srv.Client()}
	for range 2 {
		got, err := c.Comments(context.Background(), repo, 1)
		if err != nil || len(got) != 2 || got[1].Body != "b" {
			t.Fatalf("comments %+v, %v", got, err)
		}
	}
	if conditional != 2 {
		t.Fatalf("%d conditional hits, want 2", conditional)
	}
}

func TestConfigRejectsBadRepos(t *testing.T) {
	for _, c := range []Config{{}, {Repos: []Repo{{Repo: "acme", Channel: "x"}}}, {Repos: []Repo{{Repo: "a/b", Channel: "bad channel"}}},
		{Repos: []Repo{{Repo: "a/b", Channel: "x"}, {Repo: "a/b", Channel: "y"}}}} {
		if err := c.Validate(); err == nil {
			t.Fatalf("%+v validated", c)
		}
	}
}

func TestAMappedPersonsCommentWakesNoCaptain(t *testing.T) {
	h := newHarness(t, false)
	h.bridge.Config.Repos[0].Channel = "m/app/login"
	if _, err := h.store.Post(h.ctx, bus.PostInput{Channel: "m/app/login", Author: "aviral/captain-login", Text: "started"}); err != nil {
		t.Fatal(err)
	}
	h.pr(12, "abc1234def")
	h.api.comments[12] = []Comment{{ID: 1, Body: "please rebase", User: User{"aviral-gh"}}}
	h.once()
	if ms := h.read(bus.ReadFilter{Author: "aviral"}); len(ms) != 1 || ms[0].Text != "please rebase" {
		t.Fatalf("mirrored %+v", ms)
	}
	if got, err := h.store.Inbox(h.ctx, bus.InboxQuery{Actor: "aviral/captain-login"}); err != nil || len(got) != 0 {
		t.Fatalf("the captain hears %+v, %v", got, err)
	}
}
