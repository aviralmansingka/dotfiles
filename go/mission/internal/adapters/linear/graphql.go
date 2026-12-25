package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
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
		return fmt.Errorf("linear: GraphQL request failed: %s", result.Errors[0])
	}
	if result.Data == nil {
		return errors.New("linear: GraphQL request failed")
	}
	return nil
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
