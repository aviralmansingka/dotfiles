package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/app/dispatch/policy"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/grant"
)

type fakeIssuer struct {
	mu       sync.Mutex
	env      map[string]string
	lifetime time.Duration
	err      error
	requests []grant.Request
}

func (f *fakeIssuer) Issue(ctx context.Context, r grant.Request) (grant.Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r)
	if f.err != nil {
		return grant.Grant{}, f.err
	}
	return grant.Grant{Env: f.env, Expires: time.Now().Add(f.lifetime)}, nil
}

func (f *dispatchFixture) envs() []map[string]string {
	f.t.Helper()
	matches, _ := filepath.Glob(filepath.Join(f.logs, "run.*.env"))
	slices.Sort(matches)
	var out []map[string]string
	for _, m := range matches {
		data, err := os.ReadFile(m)
		must(f.t, err)
		env := map[string]string{}
		for _, line := range strings.Split(string(data), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				env[k] = v
			}
		}
		out = append(out, env)
	}
	return out
}

func TestDispatchHandsTheTurnTokensButNeverTheKeys(t *testing.T) {
	f := newDispatchFixture(t, "trooper-demo-1")
	t.Setenv("MISSION_GITHUB_APP_ID", "4242")
	t.Setenv("MISSION_GITHUB_APP_PRIVATE_KEY", "-----BEGIN RSA PRIVATE KEY-----")
	t.Setenv("MISSION_GITHUB_INSTALLATION_ID", "77")
	t.Setenv("MISSION_LINEAR_CLIENT_SECRET", "linear-client-secret")
	t.Setenv("MISSION_LINEAR_REFRESH_TOKEN", "linear-refresh")
	t.Setenv("MISSION_LINEAR_STATE_KEY", "state-key")
	t.Setenv("MISSION_BUS", "postgres://u:db-password@db.example/mission")
	t.Setenv("MISSION_R2_SECRET_ACCESS_KEY", "r2-secret")
	t.Setenv("GH_TOKEN", "ambient-token")
	f.cfg.GitHub = policy.GitHub{Repos: []string{"dotfiles", "vault"}}
	gh := &fakeIssuer{env: map[string]string{"GH_TOKEN": "ghs_turn", "MISSION_GITHUB_REPOS": "ana/dotfiles,ana/vault"}, lifetime: time.Hour}
	lin := &fakeIssuer{env: map[string]string{"LINEAR_API_KEY": "lin_oauth_turn"}, lifetime: 24 * time.Hour}
	f.github, f.linear = gh, lin
	f.cfg.Linear.Teams = []string{"MTEST"}
	f.say("general", "@trooper-demo-1 open a PR")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v", jobs)
	}
	envs := f.envs()
	if len(envs) != 1 {
		t.Fatalf("runs = %d", len(envs))
	}
	env := envs[0]
	if env["GH_TOKEN"] != "ghs_turn" || env["LINEAR_API_KEY"] != "lin_oauth_turn" || env["MISSION_GITHUB_REPOS"] != "ana/dotfiles,ana/vault" {
		t.Fatalf("env lacks the turn tokens: %v", env)
	}
	for k, v := range env {
		if Withheld(k) || strings.Contains(v, "PRIVATE KEY") || v == "linear-refresh" || v == "linear-client-secret" || v == "state-key" || v == "r2-secret" || strings.Contains(v, "db-password") {
			t.Errorf("the harness saw %s", k)
		}
	}
	if got := lin.requests[0].Teams; !slices.Equal(got, []string{"MTEST"}) {
		t.Fatalf("linear teams %v", got)
	}
	r := gh.requests[0]
	if r.Actor != "aviral/trooper-demo-1" || r.Channel != "general" || !slices.Equal(r.Repos, []string{"dotfiles", "vault"}) || r.Permissions["contents"] != "write" || r.Permissions["metadata"] != "read" {
		t.Fatalf("request %+v", r)
	}
	if r.Until.Before(time.Now()) {
		t.Fatalf("until %v", r.Until)
	}
}

func TestDispatchPicksReposByChannel(t *testing.T) {
	p := policy.GitHub{Repos: []string{"dotfiles", "vault", "missions"}, Channels: map[string][]string{
		"m/*":            {"missions"},
		"m/notes-*":      {"vault", "missions"},
		"m/notes-backup": {"vault"},
		"private":        {},
	}}
	for channel, want := range map[string][]string{
		"general":        {"dotfiles", "vault", "missions"},
		"m/fix-ci":       {"missions"},
		"m/notes-sort":   {"vault", "missions"},
		"m/notes-backup": {"vault"},
		"private":        {},
	} {
		if got := p.ReposFor(channel); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", channel, got, want)
		}
	}
}

func TestDispatchSkipsGitHubWhenTheChannelGetsNoRepos(t *testing.T) {
	f := newDispatchFixture(t, "trooper-demo-1")
	t.Setenv("GH_TOKEN", "")
	f.cfg.GitHub = policy.GitHub{Channels: map[string][]string{"m/*": {"missions"}}}
	gh := &fakeIssuer{env: map[string]string{"GH_TOKEN": "ghs_turn"}, lifetime: time.Hour}
	f.github = gh
	f.say("general", "@trooper-demo-1 hi")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v", jobs)
	}
	if len(gh.requests) != 0 || f.envs()[0]["GH_TOKEN"] != "" {
		t.Fatalf("minted for a channel with no repos: %+v", gh.requests)
	}
}

func TestDispatchFailsClearlyWhenATokenWouldExpireMidTurn(t *testing.T) {
	f := newDispatchFixture(t, "trooper-demo-1")
	f.cfg.GitHub = policy.GitHub{Repos: []string{"dotfiles"}}
	f.cfg.Tries = 1
	f.github = &fakeIssuer{env: map[string]string{"GH_TOKEN": "ghs_turn"}, lifetime: time.Minute}
	m := f.say("general", "@trooper-demo-1 hi")
	jobs := f.once()
	if len(jobs) != 1 || jobs[0].State != "failed" || !strings.Contains(jobs[0].Note, "github token expires at") || !strings.Contains(jobs[0].Note, "10m0s timeout") {
		t.Fatalf("jobs = %+v", jobs)
	}
	if len(f.runs()) != 0 {
		t.Fatal("the harness ran without a usable token")
	}
	if r := f.replies(m.ID); len(r) != 1 || !strings.Contains(r[0].Text, "couldn't start: github token expires") {
		t.Fatalf("replies = %+v", r)
	}
}

func TestDispatchReportsAMintFailureWithoutRunning(t *testing.T) {
	f := newDispatchFixture(t, "trooper-demo-1")
	f.cfg.Tries = 1
	f.cfg.Linear.Teams = []string{"MTEST"}
	f.linear = &fakeIssuer{err: errors.New("refresh token revoked; run mission linear login")}
	f.say("general", "@trooper-demo-1 hi")
	jobs := f.once()
	if len(jobs) != 1 || jobs[0].Note != "linear token: refresh token revoked; run mission linear login" {
		t.Fatalf("jobs = %+v", jobs)
	}
	if len(f.runs()) != 0 {
		t.Fatal("the harness ran")
	}
}

func TestDispatchConfigKeepsTurnsInsideATokenLifetime(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "dispatch.yaml")
		must(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}
	if _, err := LoadConfig(write("timeout: 1h\ngithub:\n  repos: [dotfiles]\n"), fakeHarnesses); err == nil || !strings.Contains(err.Error(), "installation tokens last an hour") {
		t.Fatalf("err = %v", err)
	}
	if _, err := LoadConfig(write("timeout: 1h\n"), fakeHarnesses); err != nil {
		t.Fatalf("no github section: %v", err)
	}
	c, err := LoadConfig(write("timeout: 15m\ngithub:\n  repos: [dotfiles, ana/vault]\n  permissions: {contents: read}\n  channels:\n    \"m/*\": [missions]\n"), fakeHarnesses)
	must(t, err)
	if !slices.Equal(c.GitHub.ReposFor("m/x"), []string{"missions"}) || c.GitHub.Perms()["contents"] != "read" || len(c.GitHub.Perms()) != 1 {
		t.Fatalf("github = %+v", c.GitHub)
	}
	if _, err := LoadConfig(write("github:\n  repos: [a/b/c]\n"), fakeHarnesses); err == nil {
		t.Fatal("accepted a/b/c")
	}
}

func TestDispatchSendsTurnsToTheServerWhenOnlyItHoldsTheR2Key(t *testing.T) {
	t.Setenv("MISSION_BUS", "/lab/bus.db")
	if !slices.Contains(env(bus.DispatchJob{}, ""), "MISSION_BUS=/lab/bus.db") {
		t.Fatal("a turn lost the file bus it can open")
	}
	t.Setenv("MISSION_R2_BUCKET", "files")
	for _, kv := range env(bus.DispatchJob{}, "") {
		if strings.HasPrefix(kv, "MISSION_BUS=") || strings.HasPrefix(kv, "MISSION_R2_") {
			t.Errorf("the turn saw %s", kv)
		}
	}
}

func TestDispatchNeedsTheLinearTeamsAgentsMayUse(t *testing.T) {
	f := newDispatchFixture(t, "trooper-demo-1")
	f.cfg.Tries = 1
	lin := &fakeIssuer{env: map[string]string{"LINEAR_API_KEY": "lin_oauth_turn"}, lifetime: time.Hour}
	f.linear = lin
	f.say("general", "@trooper-demo-1 hi")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "failed" || jobs[0].Note != ErrNoLinearTeams.Error() {
		t.Fatalf("jobs = %+v", jobs)
	}
	if len(lin.requests) != 0 || len(f.runs()) != 0 {
		t.Fatal("asked for a token with no team limit")
	}
}

func TestLoginsForAnOpenPaneFollowTheChannelAndExpireWithTheFirstToken(t *testing.T) {
	f := newDispatchFixture(t)
	f.cfg.GitHub = policy.GitHub{Repos: []string{"dotfiles"}, Channels: map[string][]string{"m/vault/*": {"vault"}}}
	f.cfg.Linear.Teams = []string{"MTEST"}
	gh := &fakeIssuer{env: map[string]string{"GH_TOKEN": "ghs_pane"}, lifetime: time.Hour}
	d := New(f.store, f.cfg, fakeHarnesses, nil, nil)
	d.GitHub, d.Linear = gh, &fakeIssuer{env: map[string]string{"LINEAR_API_KEY": "lin_pane"}, lifetime: 24 * time.Hour}
	env, expires, err := d.Logins(context.Background(), "commander", "m/vault/x")
	must(t, err)
	if env["GH_TOKEN"] != "ghs_pane" || env["LINEAR_API_KEY"] != "lin_pane" || !slices.Equal(gh.requests[0].Repos, []string{"vault"}) {
		t.Fatalf("env %v, request %+v", env, gh.requests[0])
	}
	if left := time.Until(expires); left < 59*time.Minute || left > time.Hour {
		t.Fatalf("expires in %s", left)
	}
}
