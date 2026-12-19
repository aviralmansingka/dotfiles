package doctor

import (
	"bytes"
	"context"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/pgbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
)

func fileBus(t *testing.T) (string, *sqlitebus.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bus.db")
	s, err := openFile(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return path, s
}

func remoteBus(t *testing.T, b httpbus.Backend, tokens map[string]string) string {
	t.Helper()
	srv := httptest.NewServer(&httpbus.Handler{Backend: b, Tokens: tokens})
	t.Cleanup(srv.Close)
	return srv.URL
}

type remote struct{ *httpbus.Client }

func (remote) Allowed(principal, actor string) bool { return httpbus.Allowed(principal, actor) }

func onFile(path string) func() (Target, error) {
	return func() (Target, error) {
		return Target{Where: "file bus " + path, Open: func(ctx context.Context) (Bus, error) { return openFile(ctx, path) }}, nil
	}
}

func onPostgres(loc string) func() (Target, error) {
	return func() (Target, error) {
		return Target{Where: "postgres bus", Open: func(ctx context.Context) (Bus, error) { return openPostgres(ctx, loc) }}, nil
	}
}

func onRemote(t *testing.T, loc, token string) func() (Target, error) {
	t.Setenv("MISSION_BUS_TOKEN", token)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cache := t.TempDir()
	return func() (Target, error) {
		return Target{Where: loc, Dial: func() (Remote, error) {
			c, err := httpbus.Dial(loc, nil)
			if err != nil {
				return nil, err
			}
			c.Cache = blobstore.Dir(cache)
			return remote{c}, nil
		}}, nil
	}
}

func doctorChecks(t *testing.T, locate func() (Target, error), agent string, wait time.Duration) ([]Check, string) {
	t.Helper()
	var out bytes.Buffer
	checks := Run(context.Background(), &out, locate, "ana", agent, wait)
	return checks, out.String()
}

func wantChecks(t *testing.T, checks []Check, out string, names ...string) {
	t.Helper()
	got := []string{}
	for _, c := range checks {
		got = append(got, c.Name)
		if !c.OK {
			t.Errorf("%s failed: %s", c.Name, c.Detail)
		}
	}
	if !slices.Equal(got, names) {
		t.Fatalf("checks = %v, want %v\n%s", got, names, out)
	}
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != len(checks) || !strings.HasPrefix(lines[0], "ok    bus ") {
		t.Fatalf("output:\n%s", out)
	}
}

func wantProbesDeleted(t *testing.T, s bus.Store) {
	t.Helper()
	msgs, err := s.Read(context.Background(), bus.ReadFilter{Channel: Channel})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) == 0 {
		t.Fatal("no probes reached the bus")
	}
	for _, m := range msgs {
		if m.DeletedAt == nil || m.Text != "" {
			t.Fatalf("probe #%d by %s was left: %q", m.ID, m.Author, m.Text)
		}
	}
	channels, _ := s.Channels(context.Background(), bus.ChannelFilter{})
	for _, c := range channels {
		if c.Path == Channel {
			t.Fatalf("the probe channel is listed: %+v", c)
		}
	}
}

var directChecks = []string{"bus", "identity", "post", "long-poll", "attachment", "cleanup"}
var remoteChecks = []string{"bus", "token", "identity", "post", "long-poll", "attachment", "cleanup"}

func TestDoctorPassesOnAFileBus(t *testing.T) {
	path, s := fileBus(t)
	checks, out := doctorChecks(t, onFile(path), "", 0)
	wantChecks(t, checks, out, directChecks...)
	if !strings.Contains(out, "stored in the bus") {
		t.Fatalf("output:\n%s", out)
	}
	wantProbesDeleted(t, s)
}

func TestDoctorPassesOnPostgres(t *testing.T) {
	loc := pgbus.ScratchURL(t)
	checks, out := doctorChecks(t, onPostgres(loc), "", 0)
	wantChecks(t, checks, out, directChecks...)
	s, err := openPostgres(context.Background(), loc)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	wantProbesDeleted(t, s)
}

func TestDoctorPassesOverHTTPS(t *testing.T) {
	_, s := fileBus(t)
	checks, out := doctorChecks(t, onRemote(t, remoteBus(t, s, map[string]string{"ana": "ana-token"}), "ana-token"), "", 0)
	wantChecks(t, checks, out, remoteChecks...)
	if !strings.Contains(out, "principal ana") || !strings.Contains(out, "through the bus server") {
		t.Fatalf("output:\n%s", out)
	}
	wantProbesDeleted(t, s)
}

func TestDoctorMovesAttachmentsThroughPresignedURLs(t *testing.T) {
	bucket := blobstore.ScratchBucket(t)
	s, err := openPostgres(context.Background(), pgbus.ScratchURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	checks, out := doctorChecks(t, onRemote(t, remoteBus(t, s, map[string]string{"ana": "ana-token"}), "ana-token"), "", 0)
	wantChecks(t, checks, out, remoteChecks...)
	host := strings.TrimPrefix(strings.TrimPrefix(bucket.Endpoint, "http://"), "https://")
	if !strings.Contains(out, "through presigned URLs at "+host) || strings.Contains(out, "X-Amz-Signature") {
		t.Fatalf("output:\n%s", out)
	}
	wantProbesDeleted(t, s)
}

func TestDoctorFailsOnABadTokenOrIdentity(t *testing.T) {
	_, s := fileBus(t)
	loc := remoteBus(t, s, map[string]string{"ana": "ana-token", "bo": "bo-token"})
	for token, want := range map[string]string{
		"wrong":    "FAIL  token       " + httpbus.ErrUnauthorized.Error(),
		"bo-token": "FAIL  identity    acting as ana, but the token is for bo",
	} {
		checks, out := doctorChecks(t, onRemote(t, loc, token), "", 0)
		if !strings.Contains(out, want) || checks[len(checks)-1].OK {
			t.Fatalf("token %s:\n%s", token, out)
		}
		if strings.Contains(out, token) {
			t.Fatalf("the output shows the token:\n%s", out)
		}
	}
	if msgs, _ := s.Read(context.Background(), bus.ReadFilter{Channel: Channel}); len(msgs) != 0 {
		t.Fatalf("a failed identity check still posted: %+v", msgs)
	}
}

func TestDoctorFailsWhenTheBusIsDown(t *testing.T) {
	srv := httptest.NewServer(nil)
	srv.Close()
	checks, out := doctorChecks(t, onRemote(t, srv.URL, "t"), "", 0)
	if len(checks) != 1 || checks[0].OK || !strings.HasPrefix(out, "FAIL  bus ") {
		t.Fatalf("output:\n%s", out)
	}
}

func fakeAgent(t *testing.T, s bus.Store, agent string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := s.RegisterActor(ctx, agent, ""); err != nil {
		t.Fatal(err)
	}
	go func() {
		var after int64
		for ctx.Err() == nil {
			msgs, _ := s.Read(ctx, bus.ReadFilter{Channel: Channel, After: after})
			for _, m := range msgs {
				after = m.ID
				if slices.Contains(m.Mentions, agent) {
					time.Sleep(100 * time.Millisecond)
					s.Post(ctx, bus.PostInput{Channel: m.Channel, Re: m.ID, Author: agent, Text: "pong"})
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
}

func TestDoctorAgentReplies(t *testing.T) {
	_, s := fileBus(t)
	fakeAgent(t, s, "ana/scout")
	checks, out := doctorChecks(t, onRemote(t, remoteBus(t, s, map[string]string{"ana": "ana-token"}), "ana-token"), "scout", 5*time.Second)
	wantChecks(t, checks, out, append(remoteChecks[:6:6], "agent", "cleanup")...)
	if !strings.Contains(out, "ana/scout replied as #") {
		t.Fatalf("output:\n%s", out)
	}
	wantProbesDeleted(t, s)
}

func TestDoctorAgentSilenceAndUnknownAgentFail(t *testing.T) {
	path, s := fileBus(t)
	s.RegisterActor(context.Background(), "ana/quiet", "")
	for agent, want := range map[string]string{
		"quiet":  "FAIL  agent       no reply from ana/quiet to #",
		"nobody": "FAIL  agent       unknown mention: @ana/nobody",
	} {
		checks, out := doctorChecks(t, onFile(path), agent, 300*time.Millisecond)
		if !strings.Contains(out, want) || !checks[len(checks)-1].OK {
			t.Fatalf("agent %s:\n%s", agent, out)
		}
	}
	wantProbesDeleted(t, s)
}

func openFile(ctx context.Context, path string) (*sqlitebus.Store, error) {
	return sqlitebus.Open(ctx, path, blobstore.Dir(path+".files"))
}

func openPostgres(ctx context.Context, loc string) (*pgbus.Store, error) {
	r2, err := blobstore.R2FromEnv()
	if err != nil {
		return nil, err
	}
	var bucket blob.Bucket
	if r2 != nil {
		bucket = r2
	}
	return pgbus.Open(ctx, loc, blobstore.Dir(blobstore.CacheDir()), bucket)
}
