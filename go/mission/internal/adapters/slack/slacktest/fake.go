package slacktest

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"mission.local/prototype/internal/ports/bus"
)

type Post struct {
	Channel  string
	ThreadTS string
	Username string
	Icon     string
	Text     string
	TS       string
	Deleted  bool
}

type Upload struct {
	Channel  string
	ThreadTS string
	Name     string
	Data     []byte
}

type Status struct {
	Channel  string
	ThreadTS string
	Status   string
}

type API struct {
	Names     map[string]string
	Files     map[string][]byte
	NoStatus  bool
	mu        sync.Mutex
	posts     []Post
	ups       []Upload
	calls     int
	statuses  []Status
	reactions map[string][]string
}

func (a *API) PostMessage(_ context.Context, channel, threadTS, username, icon, text string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	ts := fmt.Sprintf("1800000000.%06d", len(a.posts)+1)
	a.posts = append(a.posts, Post{Channel: channel, ThreadTS: threadTS, Username: username, Icon: icon, Text: text, TS: ts})
	return ts, nil
}

func (a *API) SetStatus(_ context.Context, channel, threadTS, status string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if a.NoStatus {
		return fmt.Errorf("missing_scope")
	}
	a.statuses = append(a.statuses, Status{Channel: channel, ThreadTS: threadTS, Status: status})
	return nil
}

func (a *API) Statuses() []Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.statuses)
}

func (a *API) BotReactions(_ context.Context, channel, ts string) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.reactions[channel+"/"+ts]), nil
}

func (a *API) ChannelName(_ context.Context, channel string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if name, ok := a.Names[channel]; ok {
		return name, nil
	}
	return "", fmt.Errorf("conversations.info %s: channel_not_found", channel)
}

func (a *API) find(channel, ts string) (*Post, error) {
	for i := range a.posts {
		if a.posts[i].Channel == channel && a.posts[i].TS == ts && !a.posts[i].Deleted {
			return &a.posts[i], nil
		}
	}
	return nil, fmt.Errorf("message_not_found")
}

func (a *API) UpdateMessage(_ context.Context, channel, ts, text string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	p, err := a.find(channel, ts)
	if err == nil {
		p.Text = text
	}
	return err
}

func (a *API) DeleteMessage(_ context.Context, channel, ts string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if p, err := a.find(channel, ts); err == nil {
		p.Deleted = true
	}
	return nil
}

func (a *API) AddReaction(_ context.Context, channel, ts, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	key := channel + "/" + ts
	if a.reactions == nil {
		a.reactions = map[string][]string{}
	}
	if !slices.Contains(a.reactions[key], name) {
		a.reactions[key] = append(a.reactions[key], name)
		slices.Sort(a.reactions[key])
	}
	return nil
}

func (a *API) RemoveReaction(_ context.Context, channel, ts, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	key := channel + "/" + ts
	if !slices.Contains(a.reactions[key], name) {
		return nil
	}
	a.reactions[key] = slices.DeleteFunc(a.reactions[key], func(r string) bool { return r == name })
	return nil
}

func (a *API) Reactions(channel, ts string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.reactions[channel+"/"+ts])
}

func (a *API) UploadFile(_ context.Context, channel, threadTS, name string, data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	a.ups = append(a.ups, Upload{Channel: channel, ThreadTS: threadTS, Name: name, Data: slices.Clone(data)})
	return nil
}

func (a *API) DownloadFile(_ context.Context, url string, limit int64) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	data, ok := a.Files[url]
	switch {
	case !ok:
		return nil, fmt.Errorf("download %s: 404", url)
	case int64(len(data)) > limit:
		return nil, fmt.Errorf("%w: the limit is %d bytes", bus.ErrTooLarge, limit)
	}
	return slices.Clone(data), nil
}

func (a *API) UserName(_ context.Context, user string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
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

func (a *API) Uploads() []Upload {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.ups)
}

func (a *API) Calls() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

func (a *API) SetFile(url string, data []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Files == nil {
		a.Files = map[string][]byte{}
	}
	a.Files[url] = data
}
