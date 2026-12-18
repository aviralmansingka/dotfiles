package unfurl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

type SlackMessages interface {
	SlackLinkByTS(ctx context.Context, channel, ts string) (bus.SlackLink, error)
	Read(ctx context.Context, f bus.ReadFilter) ([]bus.Message, error)
}

type Resolver struct {
	HTTP     Doer
	Cache    bus.UnfurlCache
	Slack    SlackMessages
	Getenv   func(string) string
	Now      func() time.Time
	TTL      time.Duration
	Timeout  time.Duration
	MaxBytes int64
	MaxImage int64
	Blobs    bus.Blobs
}

const EnvSwitch = "MISSION_UNFURL"

func Off(getenv func(string) string) bool {
	switch strings.ToLower(getenv(EnvSwitch)) {
	case "off", "0", "false", "no":
		return true
	}
	return false
}

func New(cache bus.UnfurlCache, slack SlackMessages) *Resolver {
	var doer Doer = &http.Client{}
	if dir := os.Getenv(FixturesEnv); dir != "" {
		doer = &Fixtures{Dir: dir}
	}
	r := &Resolver{HTTP: doer, Cache: cache, Slack: slack, Getenv: os.Getenv, Now: time.Now,
		TTL: 15 * time.Minute, Timeout: 5 * time.Second, MaxBytes: 1 << 20, MaxImage: 8 << 20}
	r.Blobs, _ = cache.(bus.Blobs)
	return r
}

var errNoPreview = errors.New("no preview")

func (r *Resolver) Unfurl(ctx context.Context, raw string) (bus.Unfurl, error) {
	if u, ok := r.slackCard(ctx, raw); ok {
		return u, nil
	}
	if r.Cache != nil {
		if c, err := r.Cache.CachedUnfurl(ctx, raw); err == nil && r.Now().Sub(c.FetchedAt) < r.TTL {
			return c, nil
		}
	}
	u, err := r.Fetch(ctx, raw)
	if err != nil {
		u = bus.Unfurl{URL: raw, Kind: bus.UnfurlNone}
	}
	u.FetchedAt = r.Now().UTC()
	if r.Cache != nil {
		if serr := r.Cache.SaveUnfurl(ctx, u); serr != nil && err == nil {
			err = serr
		}
	}
	return u, err
}

func (r *Resolver) Fetch(ctx context.Context, raw string) (bus.Unfurl, error) {
	p, err := url.Parse(raw)
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
		return bus.Unfurl{}, fmt.Errorf("unfurl %q: not an http URL", raw)
	}
	if ch, ts, thread, ok := slackRef(raw); ok && r.Getenv(SlackTokenEnv) != "" {
		return r.slackFetch(ctx, raw, ch, ts, thread)
	}
	if ref, ok := githubRef(p); ok {
		return r.github(ctx, raw, ref)
	}
	if imageLink(p) {
		return r.image(ctx, raw, p)
	}
	if id, ok := linearRef(p); ok && r.Getenv("LINEAR_API_KEY") != "" {
		return r.linear(ctx, raw, id)
	}
	return r.generic(ctx, raw, p)
}

func (r *Resolver) get(ctx context.Context, method, target string, body []byte, header map[string]string) ([]byte, string, error) {
	return r.getN(ctx, method, target, body, header, r.MaxBytes)
}

func (r *Resolver) getN(ctx context.Context, method, target string, body []byte, header map[string]string, limit int64) ([]byte, string, error) {
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "mission-unfurl/1")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, "", fmt.Errorf("%s %s: %s", method, target, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	return data, resp.Header.Get("Content-Type"), err
}

func (r *Resolver) getJSON(ctx context.Context, method, target string, body []byte, header map[string]string, v any) error {
	data, _, err := r.get(ctx, method, target, body, header)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
