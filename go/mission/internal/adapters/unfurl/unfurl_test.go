package unfurl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

func resolver(f *Fixtures, env map[string]string) *Resolver {
	r := New(nil, nil)
	r.HTTP = f
	r.Getenv = func(k string) string { return env[k] }
	r.Now = func() time.Time { return time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC) }
	return r
}

const ghAPI = "GET https://api.github.com/repos/o/r/"

func TestGitHubPullRequestCard(t *testing.T) {
	f := &Fixtures{Dir: "testdata", Routes: map[string]string{
		ghAPI + "issues/7":                  "gh-issue-7.json",
		ghAPI + "pulls/7":                   "gh-pull-7.json",
		ghAPI + "commits/abc123/check-runs": "gh-checks-abc123.json",
		ghAPI + "pulls/7/reviews":           "gh-reviews-7.json",
		ghAPI + "issues/9":                  "gh-issue-9.json",
	}}
	r := resolver(f, map[string]string{"GITHUB_TOKEN": "t0k"})
	u, err := r.Fetch(context.Background(), "https://github.com/o/r/pull/7/files")
	if err != nil {
		t.Fatal(err)
	}
	if u.Kind != bus.UnfurlGitHub || u.Site != "GitHub · o/r #7" || u.Title != "Holotable: view attachments in the TUI" ||
		u.State != "open" || u.Author != "aviral" || u.Field("ci") != "passing" || u.Field("review") != "approved" || u.Description != "pull request" {
		t.Fatalf("card = %+v", u)
	}
	if got := f.Got[0].Header.Get("Authorization"); got != "Bearer t0k" {
		t.Fatalf("Authorization = %q", got)
	}
	u, err = resolver(f, nil).Fetch(context.Background(), "https://github.com/o/r/issues/9")
	if err != nil || u.State != "not planned" || u.Description != "issue" || len(u.Fields) != 0 || u.Author != "bo" {
		t.Fatalf("issue card = %+v, %v", u, err)
	}
	if got := f.Got[len(f.Got)-1].Header.Get("Authorization"); got != "" {
		t.Fatalf("unauthenticated request sent Authorization %q", got)
	}
}

func TestCIAndReviewStates(t *testing.T) {
	run := func(status, conclusion string) struct {
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	} {
		return struct {
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		}{status, conclusion}
	}
	var c ghChecks
	if ciState(c) != "" {
		t.Fatal("no runs should have no CI field")
	}
	c.CheckRuns = append(c.CheckRuns, run("completed", "success"), run("in_progress", ""))
	if ciState(c) != "pending" {
		t.Fatal(ciState(c))
	}
	c.CheckRuns = append(c.CheckRuns, run("completed", "failure"))
	if ciState(c) != "failing" {
		t.Fatal(ciState(c))
	}
	rv := []ghReview{{State: "APPROVED"}, {State: "CHANGES_REQUESTED"}}
	rv[0].User.Login, rv[1].User.Login = "a", "b"
	if reviewState(rv) != "changes requested" || reviewState(rv[:1]) != "approved" || reviewState(nil) != "" {
		t.Fatal("review states")
	}
}

func TestLinearCardNeedsAKey(t *testing.T) {
	const link = "https://linear.app/mission/issue/MIS-42/unfurl-linear-links"
	f := &Fixtures{Dir: "testdata", Routes: map[string]string{
		"POST https://api.linear.app/graphql": "linear-issue.json",
		"GET " + link:                         "page.html",
	}}
	u, err := resolver(f, map[string]string{"LINEAR_API_KEY": "lin_key"}).Fetch(context.Background(), link)
	if err != nil || u.Kind != bus.UnfurlLinear || u.Site != "Linear · MIS-42 · Mission" || u.Title != "Unfurl Linear links" ||
		u.State != "In Progress" || u.Field("assignee") != "Aviral" || u.Field("priority") != "High" {
		t.Fatalf("card = %+v, %v", u, err)
	}
	req := f.Got[0]
	body, _ := io.ReadAll(req.Body)
	if req.Header.Get("Authorization") != "lin_key" || !strings.Contains(string(body), `"id":"MIS-42"`) {
		t.Fatalf("request = %v %s", req.Header, body)
	}
	u, err = resolver(f, nil).Fetch(context.Background(), link)
	if err != nil || u.Kind != bus.UnfurlGeneric {
		t.Fatalf("without a key: %+v, %v", u, err)
	}
}

func TestGenericCardFromOpenGraphTwitterAndOEmbed(t *testing.T) {
	f := &Fixtures{Dir: "testdata", Routes: map[string]string{
		"GET https://charm.sh/blog":                 "page.html",
		"GET https://www.vids.example/watch":        "twitter.html",
		"GET https://www.vids.example/oembed?url=x": "oembed.json",
		"GET https://img.example/data":              "oembed.json",
	}}
	r := resolver(f, nil)
	u, err := r.Fetch(context.Background(), "https://charm.sh/blog")
	if err != nil || u.Kind != bus.UnfurlGeneric || u.Title != "Bubble Tea v2 & Lip Gloss v2" ||
		u.Description != "A framework for terminal apps." || u.Site != "Charm" {
		t.Fatalf("og card = %+v, %v", u, err)
	}
	u, err = r.Fetch(context.Background(), "https://www.vids.example/watch")
	if err != nil || u.Title != "Plain title" || u.Description != "Only a twitter card here." || u.Site != "VidSite" || u.Author != "Ana" {
		t.Fatalf("twitter/oembed card = %+v, %v", u, err)
	}
	if _, err := r.Fetch(context.Background(), "https://img.example/data"); !errors.Is(err, errNoPreview) {
		t.Fatalf("a non-HTML page: %v", err)
	}
}

func TestSizeCapAndTimeout(t *testing.T) {
	f := &Fixtures{Dir: "testdata", Routes: map[string]string{"GET https://charm.sh/blog": "page.html"}}
	r := resolver(f, nil)
	r.MaxBytes = 40
	if _, err := r.Fetch(context.Background(), "https://charm.sh/blog"); !errors.Is(err, errNoPreview) {
		t.Fatalf("a page cut to 40 bytes has only its doctype: %v", err)
	}
	r = resolver(&Fixtures{Dir: "testdata", Routes: map[string]string{}}, nil)
	r.HTTP = slow{}
	r.Timeout = 10 * time.Millisecond
	start := time.Now()
	if _, err := r.Fetch(context.Background(), "https://slow.example/"); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("slow fetch: %v after %v", err, time.Since(start))
	}
}

type slow struct{}

func (slow) Do(req *http.Request) (*http.Response, error) {
	<-req.Context().Done()
	return nil, req.Context().Err()
}

type memCache map[string]bus.Unfurl

func (c memCache) CachedUnfurl(_ context.Context, url string) (bus.Unfurl, error) {
	u, ok := c[url]
	if !ok {
		return u, bus.ErrNotFound
	}
	return u, nil
}

func (c memCache) SaveUnfurl(_ context.Context, u bus.Unfurl) error { c[u.URL] = u; return nil }

func TestCacheServesFreshCardsAndRemembersMisses(t *testing.T) {
	f := &Fixtures{Dir: "testdata", Routes: map[string]string{"GET https://charm.sh/blog": "page.html"}}
	r := resolver(f, nil)
	cache := memCache{}
	r.Cache = cache
	now := r.Now()
	r.Now = func() time.Time { return now }
	for range 2 {
		if u, err := r.Unfurl(context.Background(), "https://charm.sh/blog"); err != nil || u.Site != "Charm" {
			t.Fatalf("unfurl = %+v, %v", u, err)
		}
	}
	if len(f.Got) != 1 {
		t.Fatalf("%d fetches; the second unfurl should come from the cache", len(f.Got))
	}
	if u, err := r.Unfurl(context.Background(), "https://gone.example/"); err == nil || u.Kind != bus.UnfurlNone || cache["https://gone.example/"].Kind != bus.UnfurlNone {
		t.Fatalf("a miss = %+v, %v", u, err)
	}
	now = now.Add(r.TTL)
	if _, err := r.Unfurl(context.Background(), "https://charm.sh/blog"); err != nil || len(f.Got) != 3 {
		t.Fatalf("a stale card is fetched again: %d fetches, %v", len(f.Got), err)
	}
}

func TestSlackPermalinkReadsTheSyncedMessage(t *testing.T) {
	ctx := context.Background()
	s := bustest.NewFake()
	p, err := s.Post(ctx, bus.PostInput{Channel: "ops", Author: "ana", Text: "Deploy is green\nall regions"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.LinkSlack(ctx, bus.SlackLink{Message: p.Message.ID, Channel: "C0OPS", TS: "1700000000.000200", Origin: bus.SlackOriginSlack}); err != nil {
		t.Fatal(err)
	}
	f := &Fixtures{Dir: "testdata", Routes: map[string]string{}}
	r := resolver(f, nil)
	r.Slack = s
	u, err := r.Unfurl(ctx, "https://acme.slack.com/archives/C0OPS/p1700000000000200")
	if err != nil || u.Kind != bus.UnfurlSlack || u.Site != "Slack · #ops" || u.Title != "Deploy is green" ||
		u.Description != "all regions" || u.Author != "ana" || len(f.Got) != 0 {
		t.Fatalf("slack card = %+v, %v (%d fetches)", u, err, len(f.Got))
	}
	if u, _ := r.Unfurl(ctx, "https://acme.slack.com/archives/C0OPS/p1700000000000999"); u.Kind != bus.UnfurlNone || len(f.Got) != 1 {
		t.Fatalf("an unsynced permalink falls back to the generic fetch: %+v", u)
	}
}

func TestOffSwitch(t *testing.T) {
	for v, off := range map[string]bool{"off": true, "0": true, "": false, "on": false} {
		if Off(func(string) string { return v }) != off {
			t.Errorf("MISSION_UNFURL=%q", v)
		}
	}
}

func TestFixturesEnvReplacesTheNetwork(t *testing.T) {
	dir := t.TempDir()
	routes := `{"GET https://charm.sh/blog": "page.html"}`
	page, _ := os.ReadFile("testdata/page.html")
	if os.WriteFile(filepath.Join(dir, "routes.json"), []byte(routes), 0o644) != nil || os.WriteFile(filepath.Join(dir, "page.html"), page, 0o644) != nil {
		t.Fatal("write fixtures")
	}
	t.Setenv(FixturesEnv, dir)
	r := New(nil, nil)
	if _, ok := r.HTTP.(*Fixtures); !ok {
		t.Fatalf("%s does not replace the HTTP client: %T", FixturesEnv, r.HTTP)
	}
	if u, err := r.Unfurl(context.Background(), "https://charm.sh/blog"); err != nil || u.Site != "Charm" {
		t.Fatalf("unfurl = %+v, %v", u, err)
	}
	if u, _ := r.Unfurl(context.Background(), "https://elsewhere.example/"); u.Kind != bus.UnfurlNone {
		t.Fatalf("an unrouted URL = %+v", u)
	}
}

type memBlobs map[string][]byte

func (b memBlobs) SaveBlob(_ context.Context, data []byte) (string, error) {
	sha := fmt.Sprintf("%064x", len(b)+1)
	b[sha] = data
	return sha, nil
}

func (b memBlobs) BlobPath(sha string) string { return "/blobs/" + sha }

func TestImageLinksAreFetchedIntoTheBus(t *testing.T) {
	f := &Fixtures{Dir: "testdata", Routes: map[string]string{
		"GET https://img.example/pics/quad.png": "quad.png",
		"GET https://img.example/fake.png":      "page.html",
	}}
	r := resolver(f, nil)
	blobs := memBlobs{}
	r.Blobs = blobs
	u, err := r.Fetch(context.Background(), "https://img.example/pics/quad.png")
	if err != nil || u.Kind != bus.UnfurlImage || u.Title != "quad.png" || u.Field("pixels") != "2x4" || u.Field("type") != "image/png" {
		t.Fatalf("image card = %+v, %v", u, err)
	}
	if data := blobs[u.Field("sha256")]; len(data) == 0 || u.Field("size") != fmt.Sprint(len(data)) {
		t.Fatalf("the bytes are not on the bus: %v", u.Fields)
	}
	if got := f.Got[0].Header.Get("Accept"); got != "image/*" {
		t.Fatalf("Accept = %q", got)
	}
	r.MaxImage = 50
	if _, err := r.Fetch(context.Background(), "https://img.example/pics/quad.png"); err == nil || !strings.Contains(err.Error(), "over 50 bytes") {
		t.Fatalf("an image over the cap: %v", err)
	}
	r.MaxImage = 8 << 20
	if _, err := r.Fetch(context.Background(), "https://img.example/fake.png"); !errors.Is(err, errNoPreview) {
		t.Fatalf("HTML behind a .png link: %v", err)
	}
	r.Blobs = nil
	if _, err := r.Fetch(context.Background(), "https://img.example/pics/quad.png"); err == nil {
		t.Fatal("no blob store, yet an image card")
	}
}

const slackAPI = "GET https://slack.com/api/"

func TestSlackPermalinkFetchesUnsyncedMessagesWithTheBotToken(t *testing.T) {
	ctx := context.Background()
	f := &Fixtures{Dir: "testdata", Routes: map[string]string{
		slackAPI + "conversations.history?channel=C0OPS&inclusive=true&latest=1700000000.000300&limit=1&oldest=1700000000.000300":                      "slack-history.json",
		slackAPI + "conversations.replies?channel=C0OPS&inclusive=true&latest=1700000000.000400&limit=1&oldest=1700000000.000400&ts=1700000000.000100": "slack-replies.json",
		slackAPI + "conversations.info?channel=C0OPS": "slack-channel.json",
		slackAPI + "users.info?user=U0999":            "slack-user.json",
		slackAPI + "conversations.history?channel=C0SECRET&inclusive=true&latest=1700000000.000500&limit=1&oldest=1700000000.000500": "slack-not-in-channel.json",
	}}
	r := resolver(f, map[string]string{SlackTokenEnv: "xoxb-test"})
	r.Slack = bustest.NewFake()
	r.Cache = memCache{}
	link := "https://acme.slack.com/archives/C0OPS/p1700000000000300"
	for range 2 {
		u, err := r.Unfurl(ctx, link)
		if err != nil || u.Kind != bus.UnfurlSlack || u.Site != "Slack · #ops" || u.Author != "jane" ||
			u.Title != "**Deploy** is green 🚀" || u.Description != "all #ops regions, cc @**jane**" {
			t.Fatalf("slack card = %+v, %v", u, err)
		}
	}
	if len(f.Got) != 3 || f.Got[0].Header.Get("Authorization") != "Bearer xoxb-test" {
		t.Fatalf("%d fetches; the second unfurl should come from the cache", len(f.Got))
	}
	u, err := r.Unfurl(ctx, "https://acme.slack.com/archives/C0OPS/p1700000000000400?thread_ts=1700000000.000100&cid=C0OPS")
	if err != nil || u.Author != "deploybot" || u.Title != "plan.txt" || u.Site != "Slack · #ops" {
		t.Fatalf("thread reply card = %+v, %v", u, err)
	}
	u, err = r.Unfurl(ctx, "https://acme.slack.com/archives/C0SECRET/p1700000000000500")
	if err != nil || u.Kind != bus.UnfurlSlack || u.Site != "Slack" || !strings.Contains(u.Description, "invite it") {
		t.Fatalf("hidden channel card = %+v, %v", u, err)
	}
}
