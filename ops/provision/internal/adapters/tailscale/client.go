package tailscale

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const DefaultBaseURL = "https://api.tailscale.com"

const maxResponseBytes = 1 << 20

type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

type ClientConfig struct {
	HTTP           HTTPClient
	BaseURL        string
	Tailnet        string
	OAuthClientID  string
	OAuthSecretRef string
	Secrets        ports.SecretSource
	Clock          ports.Clock
	Logger         ports.Logger
}

type apiClient struct {
	http    HTTPClient
	baseURL string
	tailnet string
	cfg     ClientConfig
}

func newAPIClient(cfg ClientConfig) (*apiClient, error) {
	if cfg.HTTP == nil {
		return nil, fmt.Errorf("tailscale: http client is required")
	}
	if cfg.Secrets == nil {
		return nil, fmt.Errorf("tailscale: secret source is required")
	}
	if cfg.Logger == nil {
		return nil, fmt.Errorf("tailscale: logger is required")
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = DefaultBaseURL
	}
	parsed, err := url.Parse(base)
	if err != nil {
		return nil, fmt.Errorf("tailscale: base url: %w", err)
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopback(parsed.Hostname())) {
		return nil, fmt.Errorf("tailscale: base url must be https (http is allowed only for a loopback test endpoint), got %q", base)
	}
	tailnet := cfg.Tailnet
	if tailnet == "" {
		tailnet = "-"
	}
	return &apiClient{
		http:    cfg.HTTP,
		baseURL: strings.TrimRight(parsed.String(), "/"),
		tailnet: tailnet,
		cfg:     cfg,
	}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *apiClient) token(ctx context.Context) (domain.Secret, error) {
	if strings.TrimSpace(c.cfg.OAuthClientID) == "" {
		return domain.Secret{}, fmt.Errorf("tailscale: oauth client id is not configured")
	}
	clientSecret, err := ports.FetchSecretFrom(ctx, c.cfg.Secrets, c.cfg.OAuthSecretRef)
	if err != nil {
		return domain.Secret{}, err
	}
	defer clientSecret.Destroy()

	secretValue := strings.TrimSpace(string(clientSecret.Bytes()))

	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", c.cfg.OAuthClientID)
	form.Set("client_secret", secretValue)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v2/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return domain.Secret{}, fmt.Errorf("tailscale: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	var reply struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := c.do(ctx, req, &reply); err != nil {
		return domain.Secret{}, fmt.Errorf("tailscale: oauth token exchange: %w", err)
	}
	if strings.TrimSpace(reply.AccessToken) == "" {
		return domain.Secret{}, fmt.Errorf("tailscale: oauth token exchange returned no access token")
	}
	if reply.TokenType != "" && !strings.EqualFold(reply.TokenType, "bearer") {
		return domain.Secret{}, fmt.Errorf("tailscale: oauth token exchange returned type %q", reply.TokenType)
	}
	return domain.NewSecret("tailscale:api-token", []byte(reply.AccessToken)), nil
}

func (c *apiClient) call(ctx context.Context, token domain.Secret, method, path string, body, out any) error {
	return c.callAllowing(ctx, token, method, path, body, out, nil)
}

func (c *apiClient) delete(ctx context.Context, token domain.Secret, path string) error {
	return c.callAllowing(ctx, token, http.MethodDelete, path, nil, nil, []int{http.StatusNotFound})
}

func (c *apiClient) callAllowing(ctx context.Context, token domain.Secret, method, path string, body, out any, accept []int) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("tailscale: encode request: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("tailscale: build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+string(token.Bytes()))
	if err := c.doAllowing(ctx, req, out, accept); err != nil {
		return err
	}
	return nil
}

func (c *apiClient) doAllowing(ctx context.Context, req *http.Request, out any, accept []int) error {
	response, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", req.Method, req.URL.Path, err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("%s %s: read response: %w", req.Method, req.URL.Path, err)
	}
	ok := response.StatusCode >= 200 && response.StatusCode < 300
	for _, status := range accept {
		if response.StatusCode == status {
			ok = true
		}
	}
	if !ok {
		return fmt.Errorf("%s %s: status %d: %s",
			req.Method, req.URL.Path, response.StatusCode, domain.SanitizeMessage(string(payload)))
	}
	if out == nil || len(bytes.TrimSpace(payload)) == 0 {
		return nil
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("%s %s: decode response: %w", req.Method, req.URL.Path, err)
	}
	return nil
}

func (c *apiClient) do(ctx context.Context, req *http.Request, out any) error {
	response, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", req.Method, req.URL.Path, err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("%s %s: read response: %w", req.Method, req.URL.Path, err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("%s %s: status %d: %s",
			req.Method, req.URL.Path, response.StatusCode, domain.SanitizeMessage(string(payload)))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("%s %s: decode response: %w", req.Method, req.URL.Path, err)
	}
	return nil
}

func (c *apiClient) now() time.Time {
	if c.cfg.Clock == nil {
		return time.Now().UTC()
	}
	return c.cfg.Clock.Now().UTC()
}
