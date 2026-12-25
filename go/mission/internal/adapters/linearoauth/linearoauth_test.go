package linearoauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/grant"
)

type fakeLinear struct {
	mu        sync.Mutex
	valid     map[string]bool
	n         int
	refreshes int
	failures  int
	forms     []url.Values
	server    *httptest.Server
	life      int64
	teams     []string
}

func newLinear(t *testing.T, seeds ...string) *fakeLinear {
	f := &fakeLinear{valid: map[string]bool{}, life: 86399}
	for _, s := range seeds {
		f.valid[s] = true
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeLinear) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/oauth/token":
		r.ParseForm()
		f.forms = append(f.forms, r.PostForm)
		if r.PostForm.Get("client_id") != "client-id" || r.PostForm.Get("client_secret") != "client-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if r.PostForm.Get("code") != "the-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != "challenge-of-verifier" && r.PostForm.Get("code_verifier") != "verifier" {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
		case "refresh_token":
			old := r.PostForm.Get("refresh_token")
			if !f.valid[old] {
				f.failures++
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			delete(f.valid, old)
			f.refreshes++
		}
		f.n++
		next := fmt.Sprintf("refresh-%d", f.n)
		f.valid[next] = true
		json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("access-%d", f.n), "refresh_token": next,
			"token_type": "Bearer", "expires_in": f.life, "scope": "read,write,issues:create,comments:create"})
	case "/graphql":
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer access-") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var ask struct{ Query string }
		json.NewDecoder(r.Body).Decode(&ask)
		if strings.Contains(ask.Query, "teams(") {
			nodes := []map[string]string{}
			for _, team := range f.teams {
				nodes = append(nodes, map[string]string{"key": team})
			}
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"teams": map[string]any{"nodes": nodes, "pageInfo": map[string]bool{"hasNextPage": false}}}})
			return
		}
		w.Write([]byte(`{"data":{"viewer":{"name":"Mission"},"organization":{"name":"Acme"}}}`))
	default:
		http.NotFound(w, r)
	}
}

type memVault struct {
	mu      sync.Mutex
	sealed  string
	version int64
	before  func()
}

func (v *memVault) Credential(ctx context.Context, name string) (string, int64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.sealed, v.version, nil
}

func (v *memVault) SwapCredential(ctx context.Context, name, sealed string, version int64) (bool, error) {
	if v.before != nil {
		hook := v.before
		v.before = nil
		hook()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if name == "" {
		return false, fmt.Errorf("nameless")
	}
	if version != v.version {
		return false, nil
	}
	v.sealed, v.version = sealed, v.version+1
	return true, nil
}

var key = []byte("0123456789abcdef0123456789abcdef")

func (f *fakeLinear) client(now *time.Time) *Client {
	return &Client{ID: "client-id", Secret: "client-secret", TokenURL: f.server.URL + "/oauth/token", API: f.server.URL + "/graphql",
		AuthorizeURL: "https://linear.example/oauth/authorize", Now: func() time.Time { return *now }}
}

func TestAuthorizeAsTheAppWithPKCEAndExchangeForARefreshToken(t *testing.T) {
	f := newLinear(t)
	now := time.Now()
	c := f.client(&now)
	verifier, challenge := Verifier()
	sum := sha256.Sum256([]byte(verifier))
	if challenge != base64.RawURLEncoding.EncodeToString(sum[:]) || len(verifier) < 43 {
		t.Fatalf("pkce %q %q", verifier, challenge)
	}
	u, err := url.Parse(c.Authorize("http://localhost:8719/callback", "st4te", challenge))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	want := map[string]string{"client_id": "client-id", "redirect_uri": "http://localhost:8719/callback", "response_type": "code",
		"scope": "read,write,issues:create,comments:create", "state": "st4te", "actor": "app", "prompt": "consent",
		"code_challenge": challenge, "code_challenge_method": "S256"}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
	if strings.Contains(u.String(), "client-secret") {
		t.Fatal("the secret is in the browser URL")
	}
	tok, err := c.Exchange(context.Background(), "the-code", "http://localhost:8719/callback", "verifier")
	if err != nil || tok.Refresh != "refresh-1" || tok.Access != "access-1" || !tok.Expires.Equal(now.Add(86399*time.Second)) {
		t.Fatalf("exchange = %+v %v", tok, err)
	}
	form := f.forms[0]
	if form.Get("grant_type") != "authorization_code" || form.Get("code_verifier") != "verifier" || form.Get("redirect_uri") != "http://localhost:8719/callback" {
		t.Fatalf("form %v", form)
	}
}

func TestIssueRotatesTheRefreshTokenAndKeepsItSealed(t *testing.T) {
	f := newLinear(t, "seed-refresh")
	now := time.Now()
	v := &memVault{}
	iss := &Issuer{Client: f.client(&now), Vault: v, Key: key, Seed: "seed-refresh"}
	turn := grant.Request{Until: now.Add(15 * time.Minute)}
	g, err := iss.Issue(context.Background(), turn)
	if err != nil {
		t.Fatal(err)
	}
	if g.Env["LINEAR_API_KEY"] != "access-1" || !g.Fresh || len(g.Env) != 2 || g.Covers[0] != "Acme as Mission" {
		t.Fatalf("grant %+v", g)
	}
	for _, secret := range []string{"refresh-1", "access-1", "seed-refresh", "client-secret"} {
		if strings.Contains(v.sealed, secret) || strings.Contains(fmt.Sprint(g.Env), secret) && secret != "access-1" {
			t.Fatalf("%s is in the clear", secret)
		}
	}
	again, err := iss.Issue(context.Background(), turn)
	if err != nil || again.Env["LINEAR_API_KEY"] != "access-1" || again.Fresh || f.refreshes != 1 {
		t.Fatalf("reuse = %+v %v (%d refreshes)", again, err, f.refreshes)
	}
	now = now.Add(24 * time.Hour)
	later, err := iss.Issue(context.Background(), grant.Request{Until: now.Add(15 * time.Minute)})
	if err != nil || later.Env["LINEAR_API_KEY"] != "access-2" || f.forms[1].Get("refresh_token") != "refresh-1" {
		t.Fatalf("second refresh = %+v %v, form %v", later, err, f.forms)
	}
}

func TestAnotherContainerUsesTheStoredChainNotTheStaleSeed(t *testing.T) {
	f := newLinear(t, "seed-refresh")
	now := time.Now()
	v := &memVault{}
	a := &Issuer{Client: f.client(&now), Vault: v, Key: key, Seed: "seed-refresh"}
	b := &Issuer{Client: f.client(&now), Vault: v, Key: key, Seed: "seed-refresh"}
	if _, err := a.Issue(context.Background(), grant.Request{Until: now}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(25 * time.Hour)
	g, err := b.Issue(context.Background(), grant.Request{Until: now})
	if err != nil || g.Env["LINEAR_API_KEY"] != "access-2" {
		t.Fatalf("b = %+v %v", g, err)
	}
}

func TestALostRaceAdoptsTheWinnersRotation(t *testing.T) {
	f := newLinear(t, "seed-refresh")
	now := time.Now()
	v := &memVault{}
	a := &Issuer{Client: f.client(&now), Vault: v, Key: key, Seed: "seed-refresh"}
	b := &Issuer{Client: f.client(&now), Vault: v, Key: key, Seed: "seed-refresh"}
	b.Settle = 5 * time.Second
	type result struct {
		g   grant.Grant
		err error
	}
	loser := make(chan result, 1)
	v.before = func() {
		go func() {
			g, err := b.Issue(context.Background(), grant.Request{Until: now})
			loser <- result{g, err}
		}()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			f.mu.Lock()
			failed := f.failures > 0
			f.mu.Unlock()
			if failed {
				return
			}
		}
		t.Error("b never tried the spent refresh token")
	}
	winner, err := a.Issue(context.Background(), grant.Request{Until: now})
	if err != nil {
		t.Fatal(err)
	}
	got := <-loser
	if got.err != nil || got.g.Env["LINEAR_API_KEY"] != winner.Env["LINEAR_API_KEY"] || f.refreshes != 1 || v.version != 1 {
		t.Fatalf("loser = %+v %v; winner %v; %d refreshes, version %d", got.g, got.err, winner.Env, f.refreshes, v.version)
	}
}

func TestARefreshThatRacedAnotherContainerRereadsTheVault(t *testing.T) {
	f := newLinear(t, "seed-refresh")
	now := time.Now()
	v := &memVault{}
	a := &Issuer{Client: f.client(&now), Vault: v, Key: key, Seed: "seed-refresh"}
	if _, err := a.Issue(context.Background(), grant.Request{Until: now}); err != nil {
		t.Fatal(err)
	}
	stale, staleVersion := v.sealed, v.version
	now = now.Add(25 * time.Hour)
	if _, err := a.Issue(context.Background(), grant.Request{Until: now}); err != nil {
		t.Fatal(err)
	}
	fresh, freshVersion := v.sealed, v.version
	v.sealed, v.version = stale, staleVersion
	v.mu.Lock()
	v.mu.Unlock()
	racer := &racingVault{memVault: v, after: func() { v.sealed, v.version = fresh, freshVersion }}
	b := &Issuer{Client: f.client(&now), Vault: racer, Key: key, Seed: "seed-refresh", Settle: time.Millisecond}
	g, err := b.Issue(context.Background(), grant.Request{Until: now})
	if err != nil || g.Env["LINEAR_API_KEY"] != "access-2" {
		t.Fatalf("b = %+v %v", g, err)
	}
}

type racingVault struct {
	*memVault
	after func()
	reads int
}

func (r *racingVault) Credential(ctx context.Context, name string) (string, int64, error) {
	s, v, err := r.memVault.Credential(ctx, name)
	if r.reads++; r.reads == 1 {
		r.after()
	}
	return s, v, err
}

func TestANewLoginReplacesTheStoredChain(t *testing.T) {
	f := newLinear(t, "seed-refresh", "second-login")
	now := time.Now()
	v := &memVault{}
	first := &Issuer{Client: f.client(&now), Vault: v, Key: key, Seed: "seed-refresh"}
	if _, err := first.Issue(context.Background(), grant.Request{Until: now}); err != nil {
		t.Fatal(err)
	}
	relogged := &Issuer{Client: f.client(&now), Vault: v, Key: key, Seed: "second-login"}
	g, err := relogged.Issue(context.Background(), grant.Request{Until: now})
	if err != nil || g.Env["LINEAR_API_KEY"] != "access-2" || f.forms[1].Get("refresh_token") != "second-login" {
		t.Fatalf("relogin = %+v %v", g, err)
	}
}

func TestRevokedTokensAndAForeignKeySayWhatToRun(t *testing.T) {
	f := newLinear(t)
	now := time.Now()
	iss := &Issuer{Client: f.client(&now), Vault: &memVault{}, Key: key, Seed: "revoked", Settle: time.Millisecond}
	_, err := iss.Issue(context.Background(), grant.Request{Until: now})
	if err == nil || !strings.Contains(err.Error(), "invalid_grant") || !strings.Contains(err.Error(), "mission linear login") || strings.Contains(err.Error(), "revoked\"") {
		t.Fatalf("err = %v", err)
	}
	if _, err := (&Issuer{Client: f.client(&now), Vault: &memVault{}, Key: key}).Issue(context.Background(), grant.Request{}); err == nil || !strings.Contains(err.Error(), "mission linear login") {
		t.Fatalf("no seed: %v", err)
	}
	g := newLinear(t, "seed")
	v := &memVault{}
	if _, err := (&Issuer{Client: g.client(&now), Vault: v, Key: key, Seed: "seed"}).Issue(context.Background(), grant.Request{}); err != nil {
		t.Fatal(err)
	}
	other := []byte("ffffffffffffffffffffffffffffffff")
	if _, err := (&Issuer{Client: g.client(&now), Vault: v, Key: other}).Issue(context.Background(), grant.Request{}); err == nil || !strings.Contains(err.Error(), "not sealed by this key") {
		t.Fatalf("foreign key: %v", err)
	}
}

func TestParseStateKey(t *testing.T) {
	for _, text := range []string{strings.Repeat("ab", 32), base64.StdEncoding.EncodeToString(key)} {
		if k, err := ParseStateKey(text); err != nil || len(k) != 32 {
			t.Errorf("%q: %v", text, err)
		}
	}
	if _, err := ParseStateKey("short"); err == nil {
		t.Fatal("accepted a short key")
	}
}

func TestIssueRefusesATokenThatReachesATeamAgentsMayNotUse(t *testing.T) {
	f := newLinear(t, "seed")
	f.teams = []string{"MTEST", "MOH"}
	now := time.Now()
	v := &memVault{}
	iss := &Issuer{Client: f.client(&now), Vault: v, Key: key, Seed: "seed"}
	turn := grant.Request{Until: now.Add(time.Minute), Teams: []string{"MTEST"}}
	for _, when := range []string{"freshly minted", "kept from before"} {
		if g, err := iss.Issue(context.Background(), turn); err == nil || !strings.Contains(err.Error(), "can reach team MOH") || len(g.Env) != 0 {
			t.Fatalf("%s: %v %v", when, g, err)
		}
	}
	if v.version != 1 {
		t.Fatalf("a refused token lost the rotated refresh token: version %d", v.version)
	}
	f.teams = []string{"MTEST"}
	if g, err := iss.Issue(context.Background(), turn); err != nil || g.Env["LINEAR_API_KEY"] == "" {
		t.Fatalf("limited app: %v", err)
	}
}
