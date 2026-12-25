package missions

import (
	"context"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type Spec struct {
	Handle  string          `json:"handle"`
	Mission mission.Mission `json:"mission"`
}

const (
	Completed  = "completed"
	NotPlanned = "not_planned"
)

type Item struct {
	Key       string    `json:"key"`
	Ref       string    `json:"ref"`
	URL       string    `json:"url"`
	State     string    `json:"state,omitempty"`
	Closed    bool      `json:"closed"`
	Reason    string    `json:"reason,omitempty"`
	Assigned  bool      `json:"assigned,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Comment struct {
	Item   string    `json:"item"`
	ID     string    `json:"id"`
	Author string    `json:"author"`
	Body   string    `json:"body"`
	At     time.Time `json:"at"`
}

type Snapshot struct {
	Name     string    `json:"name"`
	Project  string    `json:"project,omitempty"`
	Spec     Spec      `json:"spec"`
	Items    []Item    `json:"items"`
	Comments []Comment `json:"comments"`
}

type ItemView struct {
	Key    string `json:"key"`
	State  string `json:"state"`
	Closed bool   `json:"closed"`
	Reason string `json:"reason,omitempty"`
	Assign bool   `json:"assign,omitempty"`
}

type Note struct {
	Item string `json:"item"`
	Key  string `json:"key"`
	Body string `json:"body"`
}

type View struct {
	Items []ItemView `json:"items"`
	Notes []Note     `json:"notes"`
}

type Specs interface {
	Publish(ctx context.Context, s Spec, t *mission.Ticket) (mission.Ticket, error)
	Fetch(ctx context.Context, t mission.Ticket, since time.Time) (Snapshot, error)
	Project(ctx context.Context, t mission.Ticket, v View) error
	Changed(ctx context.Context, since time.Time) ([]string, error)
	Open(ctx context.Context) ([]string, error)
}

func (s Snapshot) Item(key string) (Item, bool) {
	for _, it := range s.Items {
		if it.Key == key {
			return it, true
		}
	}
	return Item{}, false
}
