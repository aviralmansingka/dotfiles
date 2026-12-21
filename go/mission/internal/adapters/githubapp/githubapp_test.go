package githubapp

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/grant"
)

type fakeGitHub struct {
	t        *testing.T
	pub      *rsa.PublicKey
	appID    string
	requests []map[string]any
	server   *httptest.Server
	now      time.Time
}

func newFake(t *testing.T, pub *rsa.PublicKey, now time.Time) *fakeGitHub {
	f := &fakeGitHub{t: t, pub: pub, appID: "4242", now: now}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGitHub) verify(r *http.Request) bool {
	jwt, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	parts := strings.Split(jwt, ".")
	if !ok || len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(f.pub, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Iat, Exp int64
		Iss      string
	}
	if json.Unmarshal(raw, &claims) != nil || claims.Iss != f.appID {
		return false
	}
	now := f.now.Unix()
	return claims.Iat <= now && claims.Exp > now && claims.Exp-claims.Iat <= 600
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/app/installations/77/access_tokens":
		if !f.verify(r) {
			http.Error(w, `{"message":"bad jwt"}`, http.StatusUnauthorized)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.requests = append(f.requests, body)
		var repos []map[string]string
		for _, n := range body["repositories"].([]any) {
			if n == "private-elsewhere" {
				http.Error(w, `{"message":"There is at least one repository that does not exist or is not accessible to the parent installation."}`, http.StatusUnprocessableEntity)
				return
			}
			repos = append(repos, map[string]string{"full_name": "ana/" + n.(string)})
		}
		json.NewEncoder(w).Encode(map[string]any{"token": "ghs_turn", "expires_at": f.now.Add(time.Hour).Format(time.RFC3339), "permissions": body["permissions"], "repositories": repos})
	case r.URL.Path == "/app":
		if !f.verify(r) {
			http.Error(w, "{}", http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"slug":"ana-missions"}`))
	case r.URL.Path == "/users/ana-missions[bot]":
		w.Write([]byte(`{"id":991}`))
	default:
		http.NotFound(w, r)
	}
}

func testKey(t *testing.T) *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestParseKeyAcceptsPEMEscapedPEMAndBase64(t *testing.T) {
	k := testKey(t)
	pkcs1 := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	pkcs8 := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	for name, text := range map[string]string{
		"pkcs1":   pkcs1,
		"pkcs8":   pkcs8,
		"escaped": strings.ReplaceAll(pkcs1, "\n", `\n`),
		"base64":  base64.StdEncoding.EncodeToString([]byte(pkcs1)),
	} {
		got, err := ParseKey(text)
		if err != nil || !got.Equal(k) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ParseKey("not a key"); err == nil || strings.Contains(err.Error(), "not a key") {
		t.Fatalf("garbage: %v", err)
	}
}

func TestJWTClaimsAndSignatureVerifyAgainstThePublicKey(t *testing.T) {
	k := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	a := &App{ID: "4242", Key: k, Now: func() time.Time { return now }}
	jwt, err := a.JWT()
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeGitHub{pub: &k.PublicKey, appID: "4242", now: now}
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+jwt)
	if !f.verify(req) {
		t.Fatal("jwt does not verify")
	}
	parts := strings.Split(jwt, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	json.Unmarshal(raw, &claims)
	if claims["iss"] != "4242" || int64(claims["iat"].(float64)) != now.Unix()-60 || int64(claims["exp"].(float64)) != now.Unix()+540 {
		t.Fatalf("claims %v", claims)
	}
	head, _ := base64.RawURLEncoding.DecodeString(parts[0])
	if string(head) != `{"alg":"RS256","typ":"JWT"}` {
		t.Fatalf("header %s", head)
	}
	other := testKey(t)
	f.pub = &other.PublicKey
	if f.verify(req) {
		t.Fatal("verified against the wrong key")
	}
}

func TestMintNarrowsReposAndPermissions(t *testing.T) {
	k := testKey(t)
	now := time.Now().Truncate(time.Second)
	f := newFake(t, &k.PublicKey, now)
	a := &App{ID: "4242", Installation: "77", Key: k, BaseURL: f.server.URL, Now: func() time.Time { return now }}
	perms := map[string]string{"contents": "write", "issues": "write"}
	g, err := a.Issue(context.Background(), grant.Request{Repos: []string{"ana/vault", "dotfiles"}, Permissions: perms})
	if err != nil {
		t.Fatal(err)
	}
	body := f.requests[0]
	if got := body["repositories"].([]any); len(got) != 2 || got[0] != "vault" || got[1] != "dotfiles" {
		t.Fatalf("repositories %v", got)
	}
	if got := body["permissions"].(map[string]any); len(got) != 2 || got["contents"] != "write" || got["issues"] != "write" {
		t.Fatalf("permissions %v", got)
	}
	if !slices.Equal(g.Covers, []string{"ana/dotfiles", "ana/vault"}) || !g.Expires.Equal(now.Add(time.Hour)) {
		t.Fatalf("grant %+v", g)
	}
	want := map[string]string{
		"GH_TOKEN": "ghs_turn", "GITHUB_TOKEN": "ghs_turn",
		"MISSION_GITHUB_REPOS": "ana/dotfiles,ana/vault", "MISSION_GITHUB_TOKEN_EXPIRES": now.Add(time.Hour).UTC().Format(time.RFC3339),
		"GIT_AUTHOR_NAME": "ana-missions[bot]", "GIT_COMMITTER_NAME": "ana-missions[bot]",
		"GIT_AUTHOR_EMAIL": "991+ana-missions[bot]@users.noreply.github.com", "GIT_COMMITTER_EMAIL": "991+ana-missions[bot]@users.noreply.github.com",
	}
	for k, v := range want {
		if g.Env[k] != v {
			t.Errorf("%s = %q, want %q", k, g.Env[k], v)
		}
	}
	if len(g.Env) != len(want) {
		t.Errorf("env %v", g.Env)
	}
	for _, v := range g.Env {
		if strings.Contains(v, "PRIVATE KEY") {
			t.Fatal("the key reached the grant")
		}
	}
}

func TestMintRefusesNoReposAndReportsAnInaccessibleOne(t *testing.T) {
	k := testKey(t)
	now := time.Now()
	f := newFake(t, &k.PublicKey, now)
	a := &App{ID: "4242", Installation: "77", Key: k, BaseURL: f.server.URL}
	if _, err := a.Mint(context.Background(), nil, nil); err == nil {
		t.Fatal("minted a token for every repository")
	}
	_, err := a.Mint(context.Background(), []string{"private-elsewhere"}, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 422") || !strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("err %v", err)
	}
	wrong := &App{ID: "4242", Installation: "77", Key: testKey(t), BaseURL: f.server.URL}
	if _, err := wrong.Mint(context.Background(), []string{"dotfiles"}, nil); err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("wrong key: %v", err)
	}
}
