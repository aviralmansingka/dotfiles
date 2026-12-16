package slacktest

import (
	"context"
	"fmt"
	"slices"
	"sync"
)

type Post struct {
	Channel  string
	ThreadTS string
	Username string
	Text     string
	TS       string
}

type API struct {
	Names map[string]string
	mu    sync.Mutex
	posts []Post
}

func (a *API) PostMessage(_ context.Context, channel, threadTS, username, text string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ts := fmt.Sprintf("1800000000.%06d", len(a.posts)+1)
	a.posts = append(a.posts, Post{Channel: channel, ThreadTS: threadTS, Username: username, Text: text, TS: ts})
	return ts, nil
}

func (a *API) UserName(_ context.Context, user string) (string, error) {
	if name, ok := a.Names[user]; ok {
		return name, nil
	}
	return "", fmt.Errorf("users.info %s: user_not_found", user)
}

func (a *API) Posts() []Post {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.posts)
}
