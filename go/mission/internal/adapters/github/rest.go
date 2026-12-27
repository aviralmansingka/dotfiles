package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"

	"mission.local/prototype/internal/ports/missions"
)

const (
	reasonLimit = 300
	bodyLimit   = 8 << 10
)

func token(ctx context.Context) (string, error) {
	if key := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); key != "" {
		return key, nil
	}
	out, err := exec.CommandContext(ctx, "gh", "auth", "token").Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return "", fmt.Errorf("github: set GITHUB_TOKEN or sign in with gh: %w", missions.ErrNoLogin)
	}
	return strings.TrimSpace(string(out)), nil
}

type rest struct {
	ctx       context.Context
	base, key string
}

func (api rest) request(method, path string, payload, result any) error {
	var body bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(api.ctx, method, api.base+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+api.key)
	req.Header.Set("Accept", "application/vnd.github+json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if reason := refusal(resp.Body, api.key); reason != "" {
			return errors.New(clip(fmt.Sprintf("github: %s %s: %s: %s", method, path, resp.Status, reason), reasonLimit))
		}
		return fmt.Errorf("github: %s %s: %s", method, path, resp.Status)
	}
	if result == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(result)
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func refusal(r io.Reader, secret string) string {
	data, err := io.ReadAll(io.LimitReader(r, bodyLimit))
	if err != nil || len(data) == 0 {
		return ""
	}
	var f struct {
		Message string            `json:"message"`
		Errors  []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(data, &f) != nil {
		return ""
	}
	var parts []string
	if msg := clip(f.Message, reasonLimit); msg != "" {
		parts = append(parts, msg)
	}
	for _, raw := range f.Errors {
		var plain string
		if json.Unmarshal(raw, &plain) == nil {
			if plain = clip(plain, reasonLimit); plain != "" {
				parts = append(parts, plain)
			}
			continue
		}
		var e struct {
			Message  string `json:"message"`
			Resource string `json:"resource"`
			Field    string `json:"field"`
			Code     string `json:"code"`
			Value    any    `json:"value"`
		}
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if msg := clip(e.Message, reasonLimit); msg != "" {
			parts = append(parts, msg)
			continue
		}
		var detail []string
		for _, s := range []string{e.Resource, e.Field, e.Code} {
			if s = clip(s, reasonLimit); s != "" {
				detail = append(detail, s)
			}
		}
		head := strings.Join(detail, " ")
		if e.Value != nil {
			if b, err := json.Marshal(e.Value); err == nil && string(b) != `""` {
				v := clip(string(b), reasonLimit)
				if head != "" {
					head += ": " + v
				} else {
					head = v
				}
			}
		}
		if head != "" {
			parts = append(parts, head)
		}
	}
	reason := strings.Join(parts, ": ")
	if secret != "" {
		reason = strings.ReplaceAll(reason, secret, "[redacted]")
	}
	return clip(reason, reasonLimit)
}

func list[T any](api rest, path string) ([]T, error) {
	var all []T
	for page := 1; ; page++ {
		var batch []T
		if err := api.request("GET", fmt.Sprintf("%sper_page=100&page=%d", path, page), nil, &batch); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < 100 {
			return all, nil
		}
	}
}
