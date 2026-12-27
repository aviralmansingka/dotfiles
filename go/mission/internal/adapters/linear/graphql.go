package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	reasonLimit = 300
	bodyLimit   = 8 << 10
)

type api struct {
	ctx           context.Context
	endpoint, key string
}

type fields map[string]any

func (a api) query(query string, variables fields, data any) error {
	body, err := json.Marshal(fields{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(a.ctx, http.MethodPost, a.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", Authorization(a.key))
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if reason := refusal(resp.Body, a.key); reason != "" {
			return errors.New(clip(fmt.Sprintf("linear: HTTP %d: %s", resp.StatusCode, reason), reasonLimit))
		}
		return fmt.Errorf("linear: HTTP %d", resp.StatusCode)
	}
	result := struct {
		Data   any
		Errors []graphQLError
	}{Data: data}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return errors.New("linear: invalid GraphQL response")
	}
	if len(result.Errors) > 0 {
		reason := clip(result.Errors[0].String(), reasonLimit)
		if a.key != "" {
			reason = strings.ReplaceAll(reason, a.key, "[redacted]")
		}
		return errors.New(clip(fmt.Sprintf("linear: GraphQL request failed: %s", reason), reasonLimit))
	}
	if result.Data == nil {
		return errors.New("linear: GraphQL request failed")
	}
	return nil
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
	var result struct {
		Errors []graphQLError
	}
	if json.Unmarshal(data, &result) != nil || len(result.Errors) == 0 {
		return ""
	}
	reason := clip(result.Errors[0].String(), reasonLimit)
	if secret != "" {
		reason = strings.ReplaceAll(reason, secret, "[redacted]")
	}
	return reason
}

type graphQLError struct {
	Message    string
	Extensions struct{ UserPresentableMessage string }
}

func (e graphQLError) String() string {
	if e.Extensions.UserPresentableMessage != "" {
		return e.Extensions.UserPresentableMessage
	}
	return e.Message
}

func Authorization(key string) string {
	if strings.HasPrefix(key, "lin_api_") || strings.HasPrefix(key, "Bearer ") {
		return key
	}
	return "Bearer " + key
}

type node struct{ ID string }
type connection[T any] struct{ Nodes []T }

type payload struct {
	Success    bool
	IssueLabel node
	Issue      issue
}

func (a api) mutate(name, query string, variables fields) (payload, error) {
	var data map[string]payload
	if err := a.query(query, variables, &data); err != nil {
		return payload{}, err
	}
	if !data[name].Success {
		return payload{}, fmt.Errorf("linear: %s failed", name)
	}
	return data[name], nil
}
