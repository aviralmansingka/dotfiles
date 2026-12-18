package main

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
	"mission.local/prototype/internal/ports/bus"
)

func doctorEnv(t *testing.T, loc string) {
	t.Helper()
	t.Setenv("MISSION_BUS", loc)
	t.Setenv("MISSION_ACTOR", "")
	t.Setenv("USER", "ana")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

func fileBus(t *testing.T) (string, *sqlitebus.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bus.db")
	s, err := sqlitebus.Open(context.Background(), path)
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

func doctorChecks(t *testing.T, agent string, wait time.Duration) ([]doctorCheck, string) {
	t.Helper()
	var out bytes.Buffer
	checks := runDoctor(context.Background(), &out, "ana", agent, wait)
	return checks, out.String()
}

func wantChecks(t *testing.T, checks []doctorCheck, out string, names ...string) {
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
	msgs, err := s.Read(context.Background(), bus.ReadFilter{Channel: doctorChannel})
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
		if c.Path == doctorChannel {
			t.Fatalf("the probe channel is listed: %+v", c)
		}
	}
}

var directChecks = []string{"bus", "identity", "post", "long-poll", "attachment", "cleanup"}
var remoteChecks = []string{"bus", "token", "identity", "post", "long-poll", "attachment", "cleanup"}

func TestDoctorPassesOnAFileBus(t *testing.T) {
	path, s := fileBus(t)
	doctorEnv(t, path)
	checks, out := doctorChecks(t, "", 0)
	wantChecks(t, checks, out, directChecks...)
	if !strings.Contains(out, "stored in the bus") {
		t.Fatalf("output:\n%s", out)
	}
	wantProbesDeleted(t, s)
}

func TestDoctorPassesOnPostgres(t *testing.T) {
	loc := pgbus.ScratchURL(t)
	doctorEnv(t, loc)
	checks, out := doctorChecks(t, "", 0)
	wantChecks(t, checks, out, directChecks...)
	if strings.Contains(out, "search_path") || strings.Contains(out, "@") {
		t.Fatalf("the output shows connection details:\n%s", out)
	}
	s, err := pgbus.Open(context.Background(), loc)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	wantProbesDeleted(t, s)
}

func TestDoctorPassesOverHTTPS(t *testing.T) {
	_, s := fileBus(t)
	doctorEnv(t, remoteBus(t, s, map[string]string{"ana": "ana-token"}))
	t.Setenv("MISSION_BUS_TOKEN", "ana-token")
	checks, out := doctorChecks(t, "", 0)
	wantChecks(t, checks, out, remoteChecks...)
	if !strings.Contains(out, "principal ana") || !strings.Contains(out, "through the bus server") {
		t.Fatalf("output:\n%s", out)
	}
	wantProbesDeleted(t, s)
}

func TestDoctorMovesAttachmentsThroughPresignedURLs(t *testing.T) {
	bucket := blobstore.ScratchBucket(t)
	s, err := pgbus.Open(context.Background(), pgbus.ScratchURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	doctorEnv(t, remoteBus(t, s, map[string]string{"ana": "ana-token"}))
	t.Setenv("MISSION_BUS_TOKEN", "ana-token")
	checks, out := doctorChecks(t, "", 0)
	wantChecks(t, checks, out, remoteChecks...)
	host := strings.TrimPrefix(strings.TrimPrefix(bucket.Endpoint, "http://"), "https://")
	if !strings.Contains(out, "through presigned URLs at "+host) || strings.Contains(out, "X-Amz-Signature") {
		t.Fatalf("output:\n%s", out)
	}
	wantProbesDeleted(t, s)
}

func TestDoctorFailsOnABadTokenOrIdentity(t *testing.T) {
	_, s := fileBus(t)
	doctorEnv(t, remoteBus(t, s, map[string]string{"ana": "ana-token", "bo": "bo-token"}))
	for token, want := range map[string]string{
		"wrong":    "FAIL  token       the server refused the token",
		"bo-token": "FAIL  identity    acting as ana, but the token is for bo",
	} {
		t.Setenv("MISSION_BUS_TOKEN", token)
		checks, out := doctorChecks(t, "", 0)
		if !strings.Contains(out, want) || checks[len(checks)-1].OK {
			t.Fatalf("token %s:\n%s", token, out)
		}
		if strings.Contains(out, token) {
			t.Fatalf("the output shows the token:\n%s", out)
		}
	}
	if msgs, _ := s.Read(context.Background(), bus.ReadFilter{Channel: doctorChannel}); len(msgs) != 0 {
		t.Fatalf("a failed identity check still posted: %+v", msgs)
	}
}

func TestDoctorFailsWhenTheBusIsDown(t *testing.T) {
	srv := httptest.NewServer(nil)
	srv.Close()
	doctorEnv(t, srv.URL)
	t.Setenv("MISSION_BUS_TOKEN", "t")
	checks, out := doctorChecks(t, "", 0)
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
			msgs, _ := s.Read(ctx, bus.ReadFilter{Channel: doctorChannel, After: after})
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
	doctorEnv(t, remoteBus(t, s, map[string]string{"ana": "ana-token"}))
	t.Setenv("MISSION_BUS_TOKEN", "ana-token")
	checks, out := doctorChecks(t, "scout", 5*time.Second)
	wantChecks(t, checks, out, append(remoteChecks[:6:6], "agent", "cleanup")...)
	if !strings.Contains(out, "ana/scout replied as #") {
		t.Fatalf("output:\n%s", out)
	}
	wantProbesDeleted(t, s)
}

func TestDoctorAgentSilenceAndUnknownAgentFail(t *testing.T) {
	path, s := fileBus(t)
	doctorEnv(t, path)
	s.RegisterActor(context.Background(), "ana/quiet", "")
	for agent, want := range map[string]string{
		"quiet":  "FAIL  agent       no reply from ana/quiet to #",
		"nobody": "FAIL  agent       unknown mention: @ana/nobody",
	} {
		checks, out := doctorChecks(t, agent, 300*time.Millisecond)
		if !strings.Contains(out, want) || !checks[len(checks)-1].OK {
			t.Fatalf("agent %s:\n%s", agent, out)
		}
	}
	wantProbesDeleted(t, s)
}

func TestDoctorCommandExitsNonZeroOnFailure(t *testing.T) {
	path, _ := fileBus(t)
	doctorEnv(t, path)
	var code int
	out := captureStdout(t, func() { code = execute([]string{"doctor"}) })
	if code != 0 || !strings.Contains(out, "ok    cleanup ") {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
	out = captureStdout(t, func() { code = execute([]string{"doctor", "--agent", "nobody", "--wait", "1s", "--json"}) })
	if code != 1 || !strings.Contains(out, `"code": "doctor_failed"`) || !strings.Contains(out, `"name": "agent"`) {
		t.Fatalf("doctor --agent = %d:\n%s", code, out)
	}
	if captureStdout(t, func() { code = execute([]string{"doctor", "--wait", "1s"}) }); code != 2 {
		t.Fatalf("--wait without --agent = %d", code)
	}
}
