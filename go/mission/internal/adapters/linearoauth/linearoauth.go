package linearoauth

import (
	"bytes"
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/grant"
)

const (
	AuthorizeURL = "https://linear.app/oauth/authorize"
	TokenURL     = "https://api.linear.app/oauth/token"
	GraphQL      = "https://api.linear.app/graphql"
	Credential   = "linear"
	assumedLife  = 24 * time.Hour
)

var Scopes = []string{"read", "write", "issues:create", "comments:create"}

type Client struct {
	ID, Secret                  string
	AuthorizeURL, TokenURL, API string
	HTTP                        *http.Client
	Now                         func() time.Time
}

type Tokens struct {
	Access, Refresh, Scope string
	Expires                time.Time
}

type HTTPError struct {
	Status int
	Code   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("linear oauth: HTTP %d %s", e.Status, e.Code)
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func Verifier() (verifier, challenge string) {
	raw := make([]byte, 32)
	rand.Read(raw)
	verifier = base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func (c *Client) Authorize(redirect, state, challenge string) string {
	q := url.Values{
		"client_id":             {c.ID},
		"redirect_uri":          {redirect},
		"response_type":         {"code"},
		"scope":                 {strings.Join(Scopes, ",")},
		"state":                 {state},
		"actor":                 {"app"},
		"prompt":                {"consent"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	return cmp.Or(c.AuthorizeURL, AuthorizeURL) + "?" + q.Encode()
}

func (c *Client) token(ctx context.Context, form url.Values) (Tokens, error) {
	form.Set("client_id", c.ID)
	form.Set("client_secret", c.Secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmp.Or(c.TokenURL, TokenURL), strings.NewReader(form.Encode()))
	if err != nil {
		return Tokens{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http().Do(req)
	if err != nil {
		return Tokens{}, fmt.Errorf("linear oauth: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        any    `json:"scope"`
		Error        string `json:"error"`
	}
	json.Unmarshal(data, &out)
	if resp.StatusCode != http.StatusOK || out.AccessToken == "" {
		return Tokens{}, &HTTPError{Status: resp.StatusCode, Code: cmp.Or(out.Error, "no access_token")}
	}
	life := assumedLife
	if out.ExpiresIn > 0 {
		life = time.Duration(out.ExpiresIn) * time.Second
	}
	scope := ""
	switch s := out.Scope.(type) {
	case string:
		scope = s
	case []any:
		for _, v := range s {
			scope += fmt.Sprint(v) + ","
		}
		scope = strings.TrimSuffix(scope, ",")
	}
	return Tokens{Access: out.AccessToken, Refresh: out.RefreshToken, Scope: scope, Expires: c.now().Add(life)}, nil
}

func (c *Client) Exchange(ctx context.Context, code, redirect, verifier string) (Tokens, error) {
	t, err := c.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if err == nil && t.Refresh == "" {
		err = errors.New("linear oauth: no refresh_token in the response; the OAuth app must issue refresh tokens")
	}
	return t, err
}

func (c *Client) Refresh(ctx context.Context, refresh string) (Tokens, error) {
	t, err := c.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	if err == nil && t.Refresh == "" {
		t.Refresh = refresh
	}
	return t, err
}

func (c *Client) query(ctx context.Context, access, query string, out any) error {
	body, _ := json.Marshal(map[string]string{"query": query})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmp.Or(c.API, GraphQL), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("linear: %w", err)
	}
	defer resp.Body.Close()
	var reply struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&reply); resp.StatusCode != http.StatusOK || err != nil || len(reply.Errors) > 0 || len(reply.Data) == 0 {
		return fmt.Errorf("linear: query: HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(reply.Data, out)
}

func (c *Client) Viewer(ctx context.Context, access string) (string, error) {
	var out struct {
		Viewer, Organization struct{ Name string }
	}
	if err := c.query(ctx, access, "query { viewer { name } organization { name } }", &out); err != nil {
		return "", err
	}
	if out.Organization.Name == "" {
		return "", errors.New("linear: the viewer query named no workspace")
	}
	return out.Organization.Name + " as " + out.Viewer.Name, nil
}

func (c *Client) Teams(ctx context.Context, access string) ([]string, error) {
	var out struct {
		Teams *struct {
			Nodes    []struct{ Key string }
			PageInfo struct{ HasNextPage bool }
		}
	}
	if err := c.query(ctx, access, "query { teams(first: 250) { nodes { key } pageInfo { hasNextPage } } }", &out); err != nil {
		return nil, err
	}
	if out.Teams == nil || out.Teams.PageInfo.HasNextPage {
		return nil, errors.New("linear: could not list every team the app can reach")
	}
	keys := make([]string, len(out.Teams.Nodes))
	for i, t := range out.Teams.Nodes {
		keys[i] = t.Key
	}
	return keys, nil
}

type record struct {
	Access  string    `json:"access"`
	Refresh string    `json:"refresh"`
	Expires time.Time `json:"expires"`
	Seed    string    `json:"seed"`
	Covers  string    `json:"covers"`
}

type Issuer struct {
	Client *Client
	Vault  grant.Vault
	Key    []byte
	Seed   string
	Settle time.Duration
}

func ParseStateKey(text string) ([]byte, error) {
	text = strings.TrimSpace(text)
	if k, err := hex.DecodeString(text); err == nil && len(k) == 32 {
		return k, nil
	}
	if k, err := base64.StdEncoding.DecodeString(text); err == nil && len(k) == 32 {
		return k, nil
	}
	return nil, errors.New("MISSION_LINEAR_STATE_KEY must be 32 bytes, hex or base64")
}

func seedID(refresh string) string {
	sum := sha256.Sum256([]byte("linear-seed:" + refresh))
	return hex.EncodeToString(sum[:8])
}

func (i *Issuer) aead() (cipher.AEAD, error) {
	block, err := aes.NewCipher(i.Key)
	if err != nil {
		return nil, errors.New("linear state key: want 32 bytes")
	}
	return cipher.NewGCM(block)
}

func (i *Issuer) seal(r record) (string, error) {
	a, err := i.aead()
	if err != nil {
		return "", err
	}
	plain, _ := json.Marshal(r)
	nonce := make([]byte, a.NonceSize())
	rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(a.Seal(nonce, nonce, plain, []byte(Credential))), nil
}

func (i *Issuer) open(sealed string) (record, error) {
	a, err := i.aead()
	if err != nil {
		return record{}, err
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < a.NonceSize() {
		return record{}, errors.New("linear state: not sealed by this key")
	}
	plain, err := a.Open(nil, raw[:a.NonceSize()], raw[a.NonceSize():], []byte(Credential))
	if err != nil {
		return record{}, errors.New("linear state: not sealed by this key (was MISSION_LINEAR_STATE_KEY rotated? run mission linear login)")
	}
	var r record
	return r, json.Unmarshal(plain, &r)
}

func (i *Issuer) load(ctx context.Context) (record, int64, error) {
	sealed, version, err := i.Vault.Credential(ctx, Credential)
	if err != nil {
		return record{}, 0, err
	}
	var r record
	if version > 0 {
		if r, err = i.open(sealed); err != nil && i.Seed == "" {
			return record{}, 0, err
		}
	}
	if i.Seed != "" && (version == 0 || err != nil || r.Seed != seedID(i.Seed)) {
		r = record{Refresh: i.Seed, Seed: seedID(i.Seed)}
	}
	if r.Refresh == "" {
		return record{}, 0, errors.New("no Linear refresh token: run mission linear login (scripts/mission-cloud linear)")
	}
	return r, version, nil
}

func (i *Issuer) Issue(ctx context.Context, req grant.Request) (grant.Grant, error) {
	until := req.Until
	if until.IsZero() {
		until = i.Client.now()
	}
	for range 4 {
		r, version, err := i.load(ctx)
		if err != nil {
			return grant.Grant{}, err
		}
		if r.Access != "" && r.Expires.After(until) {
			return i.limited(ctx, r, req.Teams, false)
		}
		t, err := i.Client.Refresh(ctx, r.Refresh)
		if err != nil {
			if i.rotatedElsewhere(ctx, version) {
				continue
			}
			var h *HTTPError
			if errors.As(err, &h) && h.Code == "invalid_grant" {
				return grant.Grant{}, fmt.Errorf("%w: the refresh token was revoked or already used; run mission linear login", err)
			}
			return grant.Grant{}, err
		}
		covers := r.Covers
		if who, err := i.Client.Viewer(ctx, t.Access); err == nil {
			covers = who
		}
		next := record{Access: t.Access, Refresh: t.Refresh, Expires: t.Expires, Seed: r.Seed, Covers: covers}
		sealed, err := i.seal(next)
		if err != nil {
			return grant.Grant{}, err
		}
		ok, err := i.Vault.SwapCredential(ctx, Credential, sealed, version)
		if err != nil {
			return grant.Grant{}, fmt.Errorf("linear state: keep the rotated refresh token: %w", err)
		}
		if ok {
			return i.limited(ctx, next, req.Teams, true)
		}
	}
	return grant.Grant{}, errors.New("linear state: lost the race to rotate the refresh token four times")
}

func (i *Issuer) limited(ctx context.Context, r record, allowed []string, fresh bool) (grant.Grant, error) {
	if len(allowed) == 0 {
		return r.grant(fresh), nil
	}
	reach, err := i.Client.Teams(ctx, r.Access)
	if err != nil {
		return grant.Grant{}, err
	}
	for _, team := range reach {
		if !slices.Contains(allowed, team) {
			return grant.Grant{}, fmt.Errorf("the Linear app can reach team %s, but agents may only use %s: change the app's team access in Linear under Settings, Applications", team, strings.Join(allowed, ", "))
		}
	}
	return r.grant(fresh), nil
}

func (i *Issuer) rotatedElsewhere(ctx context.Context, version int64) bool {
	deadline := time.Now().Add(cmp.Or(i.Settle, 5*time.Second))
	for {
		if _, now, err := i.Vault.Credential(ctx, Credential); err == nil && now != version {
			return true
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (r record) grant(fresh bool) grant.Grant {
	g := grant.Grant{
		Env:     map[string]string{"LINEAR_API_KEY": r.Access, "LINEAR_TOKEN_EXPIRES": r.Expires.UTC().Format(time.RFC3339)},
		Expires: r.Expires,
		Fresh:   fresh,
	}
	if r.Covers != "" {
		g.Covers = []string{r.Covers}
	}
	return g
}
