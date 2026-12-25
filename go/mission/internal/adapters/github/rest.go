package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"

	"mission.local/prototype/internal/ports/missions"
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
		return fmt.Errorf("github: %s %s: %s", method, path, resp.Status)
	}
	if result == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(result)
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
