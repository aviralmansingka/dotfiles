package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mission.local/prototype/internal/ports/grant"
)

const API = "https://api.github.com"

type App struct {
	ID           string
	Installation string
	Key          *rsa.PrivateKey
	BaseURL      string
	HTTP         *http.Client
	Now          func() time.Time

	mu       sync.Mutex
	identity *identity
}

type Token struct {
	Value       string
	Expires     time.Time
	Repos       []string
	Permissions map[string]string
}

type identity struct{ name, email string }

func ParseKey(text string) (*rsa.PrivateKey, error) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "-----BEGIN") {
		raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(text), ""))
		if err != nil {
			return nil, errors.New("github app key: neither PEM nor base64 of PEM")
		}
		text = string(raw)
	}
	text = strings.ReplaceAll(text, `\n`, "\n")
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("github app key: no PEM block")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("github app key: not an RSA private key")
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("github app key: not an RSA private key")
	}
	return rk, nil
}

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *App) JWT() (string, error) {
	if a.Key == nil || a.ID == "" {
		return "", errors.New("github app: needs an app id and a private key")
	}
	now := a.now()
	seg := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	head := seg(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims := seg(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": a.ID})
	sum := sha256.Sum256([]byte(head + "." + claims))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return head + "." + claims + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (a *App) call(ctx context.Context, method, path, bearer string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	base := strings.TrimSuffix(a.BaseURL, "/")
	if base == "" {
		base = API
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := a.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("github app: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct{ Message string }
		json.Unmarshal(data, &e)
		return fmt.Errorf("github app: %s %s: HTTP %d %s", method, path, resp.StatusCode, oneLine(e.Message))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("github app: %s %s: %w", method, path, err)
	}
	return nil
}

func (a *App) Mint(ctx context.Context, repos []string, permissions map[string]string) (Token, error) {
	if len(repos) == 0 {
		return Token{}, errors.New("github app: a token needs at least one repository")
	}
	if a.Installation == "" {
		return Token{}, errors.New("github app: needs an installation id")
	}
	jwt, err := a.JWT()
	if err != nil {
		return Token{}, err
	}
	names := make([]string, len(repos))
	for i, r := range repos {
		_, names[i], _ = strings.Cut(r, "/")
		if names[i] == "" {
			names[i] = r
		}
	}
	in := map[string]any{"repositories": names}
	if len(permissions) > 0 {
		in["permissions"] = permissions
	}
	var out struct {
		Token        string            `json:"token"`
		ExpiresAt    time.Time         `json:"expires_at"`
		Permissions  map[string]string `json:"permissions"`
		Repositories []struct {
			FullName string `json:"full_name"`
		} `json:"repositories"`
	}
	if err := a.call(ctx, http.MethodPost, "/app/installations/"+a.Installation+"/access_tokens", jwt, in, &out); err != nil {
		return Token{}, err
	}
	if out.Token == "" || out.ExpiresAt.IsZero() {
		return Token{}, errors.New("github app: token response has no token or expiry")
	}
	t := Token{Value: out.Token, Expires: out.ExpiresAt, Permissions: out.Permissions}
	for _, r := range out.Repositories {
		t.Repos = append(t.Repos, r.FullName)
	}
	slices.Sort(t.Repos)
	return t, nil
}

func (a *App) bot(ctx context.Context) (identity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.identity != nil {
		return *a.identity, nil
	}
	jwt, err := a.JWT()
	if err != nil {
		return identity{}, err
	}
	var app struct {
		Slug string `json:"slug"`
	}
	if err := a.call(ctx, http.MethodGet, "/app", jwt, nil, &app); err != nil {
		return identity{}, err
	}
	login := app.Slug + "[bot]"
	var user struct {
		ID int64 `json:"id"`
	}
	if err := a.call(ctx, http.MethodGet, "/users/"+login, "", nil, &user); err != nil {
		return identity{}, err
	}
	a.identity = &identity{name: login, email: strconv.FormatInt(user.ID, 10) + "+" + login + "@users.noreply.github.com"}
	return *a.identity, nil
}

func (a *App) Issue(ctx context.Context, r grant.Request) (grant.Grant, error) {
	t, err := a.Mint(ctx, r.Repos, r.Permissions)
	if err != nil {
		return grant.Grant{}, err
	}
	env := map[string]string{
		"GH_TOKEN":                     t.Value,
		"GITHUB_TOKEN":                 t.Value,
		"MISSION_GITHUB_REPOS":         strings.Join(t.Repos, ","),
		"MISSION_GITHUB_TOKEN_EXPIRES": t.Expires.UTC().Format(time.RFC3339),
	}
	if id, err := a.bot(ctx); err == nil {
		env["GIT_AUTHOR_NAME"], env["GIT_COMMITTER_NAME"] = id.name, id.name
		env["GIT_AUTHOR_EMAIL"], env["GIT_COMMITTER_EMAIL"] = id.email, id.email
	}
	return grant.Grant{Env: env, Expires: t.Expires, Covers: t.Repos, Fresh: true}, nil
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
