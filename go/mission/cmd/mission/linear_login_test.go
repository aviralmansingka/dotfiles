package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"mission.local/prototype/internal/adapters/linearoauth"
)

type fakeLinearOAuth struct {
	mu      sync.Mutex
	valid   map[string]bool
	n       int
	refresh int
	srv     *httptest.Server
}

func newFakeLinearOAuth(t *testing.T, seeds ...string) *fakeLinearOAuth {
	f := &fakeLinearOAuth{valid: map[string]bool{}}
	for _, s := range seeds {
		f.valid[s] = true
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/oauth/token":
			r.ParseForm()
			form := r.PostForm
			ok := form.Get("client_secret") == "client-secret"
			switch form.Get("grant_type") {
			case "authorization_code":
				ok = ok && form.Get("code") == "the-code" && form.Get("code_verifier") != ""
			case "refresh_token":
				ok = ok && f.valid[form.Get("refresh_token")]
				delete(f.valid, form.Get("refresh_token"))
				f.refresh++
			}
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			f.n++
			f.valid[fmt.Sprintf("lin_refresh_%d", f.n)] = true
			json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("lin_oauth_access_%d", f.n), "refresh_token": fmt.Sprintf("lin_refresh_%d", f.n), "expires_in": 86399, "scope": "read,write"})
		case "/graphql":
			w.Write([]byte(`{"data":{"viewer":{"name":"mission"},"organization":{"name":"Acme"},"teams":{"nodes":[{"key":"MTEST"}]}}}`))
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeLinearOAuth) env(t *testing.T) {
	t.Setenv("MISSION_LINEAR_CLIENT_ID", "client-id")
	t.Setenv("MISSION_LINEAR_CLIENT_SECRET", "client-secret")
	t.Setenv("MISSION_LINEAR_TOKEN_URL", f.srv.URL+"/oauth/token")
	t.Setenv("MISSION_LINEAR_API_URL", f.srv.URL+"/graphql")
}

func freeRedirect(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return fmt.Sprintf("http://localhost:%d/callback", port)
}

func TestLinearLoginTakesTheCallbackAndExchangesTheCode(t *testing.T) {
	f := newFakeLinearOAuth(t)
	f.env(t)
	redirect := freeRedirect(t)
	var link *url.URL
	tokens, who, err := linearLogin(context.Background(), linearClient(), redirect, func(s string) {
		link, _ = url.Parse(s)
		q := link.Query()
		if q.Get("actor") != "app" || q.Get("redirect_uri") != redirect || q.Get("code_challenge_method") != "S256" {
			t.Errorf("authorize link %s", s)
		}
		bad, err := http.Get(redirect + "?code=the-code&state=forged")
		if err != nil || bad.StatusCode != http.StatusBadRequest {
			t.Errorf("a forged state was accepted: %v", err)
		}
		go http.Get(redirect + "?code=the-code&state=" + q.Get("state"))
	})
	if err != nil || tokens.Refresh != "lin_refresh_1" || who != "Acme as mission" {
		t.Fatalf("login = %+v %q %v", tokens, who, err)
	}
}

func TestLinearLoginReportsARefusalAndABadRedirect(t *testing.T) {
	f := newFakeLinearOAuth(t)
	f.env(t)
	redirect := freeRedirect(t)
	_, _, err := linearLogin(context.Background(), linearClient(), redirect, func(s string) {
		link, _ := url.Parse(s)
		go http.Get(redirect + "?error=access_denied&state=" + link.Query().Get("state"))
	})
	if err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := linearLogin(context.Background(), linearClient(), "https://example.com/cb", func(string) {}); err == nil {
		t.Fatal("accepted a non-local redirect")
	}
	t.Setenv("MISSION_LINEAR_CLIENT_ID", "")
	var code int
	out := captureStdout(t, func() { code = execute([]string{"linear", "login"}) })
	if code == 0 || !strings.Contains(out, "MISSION_LINEAR_CLIENT_ID") {
		t.Fatalf("login without a client = %d %s", code, out)
	}
}

func TestDoctorRefreshesLinearInTheBusDatabaseAndThenReusesIt(t *testing.T) {
	path, _ := doctorFileBus(t)
	doctorEnv(t, path)
	f := newFakeLinearOAuth(t, "lin_refresh_seed")
	f.env(t)
	t.Setenv("MISSION_LINEAR_REFRESH_TOKEN", "lin_refresh_seed")
	t.Setenv("MISSION_LINEAR_STATE_KEY", strings.Repeat("7f", 32))
	if code, out := runDoctorCommand(t); code != 1 || !strings.Contains(out, "lists no teams agents may use") || f.refresh != 0 {
		t.Fatalf("doctor without a team limit = %d (%d refreshes):\n%s", code, f.refresh, out)
	}
	config := filepath.Join(t.TempDir(), "dispatch.yaml")
	must(t, os.WriteFile(config, []byte("linear:\n  teams: [MTEST]\n"), 0o600))
	t.Setenv("MISSION_DISPATCH_CONFIG", config)
	code, out := runDoctorCommand(t)
	if code != 0 || !strings.Contains(out, "ok    linear      minted a token for Acme as mission, valid until") {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
	code, out = runDoctorCommand(t)
	if code != 0 || !strings.Contains(out, "ok    linear      reused a token for Acme as mission") || f.refresh != 1 {
		t.Fatalf("second doctor = %d (%d refreshes):\n%s", code, f.refresh, out)
	}
	for _, secret := range []string{"lin_oauth_access", "lin_refresh", "client-secret"} {
		if strings.Contains(out, secret) {
			t.Fatalf("doctor printed %s:\n%s", secret, out)
		}
	}
	vault, done, err := linearVault(context.Background())
	must(t, err)
	defer done()
	sealed, version, err := vault.Credential(context.Background(), linearoauth.Credential)
	if err != nil || version != 1 || strings.Contains(sealed, "lin_refresh") {
		t.Fatalf("vault = %d %v", version, err)
	}
}

func TestDoctorNeedsTheDatabaseForLinearOnARemoteBus(t *testing.T) {
	path, _ := doctorFileBus(t)
	doctorEnv(t, path)
	f := newFakeLinearOAuth(t, "seed")
	f.env(t)
	t.Setenv("MISSION_LINEAR_REFRESH_TOKEN", "seed")
	t.Setenv("MISSION_LINEAR_STATE_KEY", strings.Repeat("7f", 32))
	t.Setenv("MISSION_LINEAR_STATE", "https://bus.example")
	code, out := runDoctorCommand(t)
	if code != 1 || !strings.Contains(out, "FAIL  linear      Linear refresh tokens rotate") || f.refresh != 0 {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
}
