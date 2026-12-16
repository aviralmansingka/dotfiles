package bus

import (
	"context"
	"fmt"
)

const (
	LinkOriginRemote = "remote"
	LinkOriginBus    = "bus"
)

type Link struct {
	System  string `json:"system"`
	Key     string `json:"key"`
	Message int64  `json:"message"`
	Origin  string `json:"origin"`
}

func ValidLink(l Link) error {
	if l.System == "" || l.Key == "" || l.Message <= 0 || (l.Origin != LinkOriginRemote && l.Origin != LinkOriginBus) {
		return fmt.Errorf("%w: link %+v", ErrInvalid, l)
	}
	return nil
}

type Links interface {
	PutLink(ctx context.Context, l Link) error
	LinkByKey(ctx context.Context, system, key string) (Link, error)
	LinkByMessage(ctx context.Context, system string, message int64) (Link, error)
	SyncCursor(ctx context.Context, system, name string) (string, error)
	SetSyncCursor(ctx context.Context, system, name, value string) error
}
